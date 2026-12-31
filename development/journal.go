package development

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func digestValue(x any) string { b, _ := json.Marshal(x); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func (s *state) post(kind string, v any) {
	p, ok := v.(*payment)
	if !ok {
		return
	}
	var amount int64
	var typ string
	source := p.ID
	switch kind {
	case "payment_intent.succeeded":
		if p.LatestCharge == "" {
			p.LatestCharge = "ch_" + fingerprint(p.ID)
		}
		source = p.LatestCharge
		amount, typ = p.Received, "charge"
	case "invoice.paid":
		if p.Charge == "" {
			p.Charge = "ch_" + fingerprint(p.ID)
		}
		source = p.Charge
		amount, typ = p.PaidAmount, "charge"
	case "refund.created":
		amount, typ = -p.Amount, "refund"
	case "payout.paid":
		amount, typ = -p.Amount, "payout"
	case "charge.dispute.created":
		amount, typ = -p.Amount, "adjustment"
	case "charge.dispute.closed":
		if p.Status == "won" {
			amount, typ = p.Amount, "adjustment"
		}
	}
	if amount == 0 {
		return
	}
	id := "txn_" + fingerprint(p.ID+"/"+kind)
	journal := s.collection("balance")
	if journal[id] != nil {
		return
	}
	journal[id] = fields{"object": "balance_transaction", "id": id, "source": source, "amount": amount, "fee": 0, "net": amount, "currency": p.Currency, "created": s.Clock, "type": typ, "status": "available", "available_on": s.Clock}
}
func (s *state) balance(in fields) (fields, error) {
	for k := range in {
		if !slices.Contains([]string{"type", "source", "payout", "starting_after", "ending_before", "limit"}, k) {
			return nil, denied
		}
	}
	if in["payout"] != nil {
		return nil, denied
	}
	rows := []fields{}
	for _, x := range s.collection("balance") {
		if in["type"] != nil && x["type"] != in["type"] || in["source"] != nil && x["source"] != in["source"] {
			continue
		}
		rows = append(rows, x)
	}
	sort.Slice(rows, func(i, j int) bool {
		if fmt.Sprint(rows[i]["created"]) == fmt.Sprint(rows[j]["created"]) {
			return textField(rows[i], "id") > textField(rows[j], "id")
		}
		return fmt.Sprint(rows[i]["created"]) > fmt.Sprint(rows[j]["created"])
	})
	limit := 10
	if in["limit"] != nil {
		limit = int(minor(in, "limit"))
		if limit < 1 || limit > 100 {
			return nil, denied
		}
	}
	if in["ending_before"] != nil && in["starting_after"] != nil {
		return nil, denied
	}
	for _, k := range []string{"starting_after", "ending_before"} {
		if in[k] != nil {
			idx := slices.IndexFunc(rows, func(x fields) bool { return x["id"] == in[k] })
			if idx < 0 {
				return nil, denied
			}
			if k == "starting_after" {
				rows = rows[idx+1:]
			} else {
				rows = rows[:idx]
			}
		}
	}
	more := len(rows) > limit
	if more && in["ending_before"] != nil {
		rows = rows[len(rows)-limit:]
	} else {
		rows = rows[:min(limit, len(rows))]
	}
	return fields{"object": "list", "url": "/v1/balance_transactions", "data": rows, "has_more": more}, nil
}

// Only the live authorized projection is readable. Persist revision digests,
// never a second copy of business fields or uploaded bytes.
func (s *state) knowledgeRead(p projectData, op string, in fields) (fields, error) {
	o := p.Objects[0]
	id := p.external
	if id == "" {
		return nil, denied
	}
	row := p.row(o, 0)
	delete(row, "id")
	keys := slices.Sorted(maps.Keys(row))
	if len(keys) == 0 {
		return nil, denied
	}
	cols := []fields{}
	for _, k := range keys {
		typ := o.Fields[k]
		if strings.HasPrefix(typ, "select") {
			typ = "text"
		}
		cols = append(cols, fields{"key": k, "name": k, "type": typ, "unit": ""})
	}
	meta := fields{"dataset_key": o.Key, "doc_id": id, "table_ref": o.Key, "name": p.label(0), "sheet": o.Name, "definition_version": digestValue(cols), "data_version": digestValue(row), "generation": fingerprint(id + digestValue(row)), "doc_version": 1, "row_count": 1, "complete": true, "columns": cols}
	out := fields{}
	switch op {
	case "analysis_table_catalog":
		out["tables"] = []fields{meta}
	case "analysis_table_read":
		for _, k := range strings.Fields("doc_id dataset_key generation definition_version data_version") {
			if meta[k] != in[k] {
				return nil, denied
			}
		}
		names, _ := in["fields"].([]any)
		limit, parseErr := strconv.Atoi(fmt.Sprint(in["limit"]))
		offset, err := strconv.Atoi(fmt.Sprint(in["offset"]))
		if len(names) == 0 || parseErr != nil || limit < 0 || limit > 500 || err != nil || offset < 0 {
			return nil, denied
		}
		seen := map[string]bool{}
		values := []string{}
		for _, x := range names {
			k, _ := x.(string)
			if row[k] == nil || seen[k] {
				return nil, denied
			}
			seen[k] = true
			values = append(values, fmt.Sprint(row[k]))
		}
		rows := [][]string{}
		if offset == 0 && limit > 0 {
			rows = append(rows, values)
		}
		maps.Copy(out, meta)
		out["fields"] = names
		out["rows"] = rows
		out["offset"] = offset
		out["next_offset"] = nil
		out["content_sha256"] = digestValue(rows)
	default:
		return nil, denied
	}
	return out, nil
}

var driveCondition = regexp.MustCompile(`^(name|mimeType)\s*(=|contains)\s*'([^']+)'$`)

func (s *state) syncResources(p projectData, op string, in fields, c sdk.Connection) (fields, error) {
	rows := []fields{}
	key := "value"
	token := "skip_token"
	next := "@odata.nextLink"
	calendar := textField(in, "calendar_id")
	if calendar == "" {
		calendar = "primary"
	}
	scope := digestValue([]string{c.TenantID, c.Key, s.Namespace, s.Pair, op, p.external, calendar, textField(in, "query"), textField(in, "label_id")})
	if s.Pair == workspace {
		key = "items"
		token = "page_token"
		next = "nextPageToken"
	}
	var watermark string
	switch op {
	case "sync_calendar":
		table := s.Calendars[calendar]
		for _, k := range slices.Sorted(maps.Keys(table)) {
			rows = append(rows, fields(table[k]))
		}
		if s.Pair == workspace {
			if raw := textField(in, "updated_min"); raw != "" {
				since, err := time.Parse(time.RFC3339, raw)
				if err != nil || in["sync_token"] != nil {
					return nil, denied
				}
				filtered := []fields{}
				for _, row := range rows {
					updated, e := time.Parse(time.RFC3339, textField(row, "updated"))
					if e != nil {
						return nil, denied
					}
					if !updated.Before(since) {
						filtered = append(filtered, row)
					}
				}
				rows = filtered
			}
			watermark = scope + "." + digestValue(table)
			rev := s.collection("sync_" + scope)
			if prev := textField(in, "sync_token"); prev != "" {
				prior := rev[prev]
				if prior == nil {
					return nil, denied
				}
				delta := []fields{}
				old := maps.Clone(prior)
				for _, x := range rows {
					id := textField(x, "id")
					if old[id] != digestValue(x) {
						delta = append(delta, x)
					}
					delete(old, id)
				}
				for _, id := range slices.Sorted(maps.Keys(old)) {
					delta = append(delta, fields{"id": id, "status": "cancelled"})
				}
				rows = delta
			}
			snapshot := fields{}
			for id, x := range table {
				snapshot[id] = digestValue(x)
			}
			if s.SyncHistory == nil {
				s.SyncHistory = map[string][]string{}
			}
			if rev[watermark] == nil {
				recent := s.SyncHistory[scope]
				if len(recent) >= 32 {
					delete(rev, recent[0])
					recent = recent[1:]
				}
				s.SyncHistory[scope] = append(recent, watermark)
			}
			rev[watermark] = snapshot
		}
	case "sync_email_history", "sync_outlook_mail":
		start := 0
		if op == "sync_email_history" {
			key = "history"
			raw := textField(in, "start_history_id")
			n, e := strconv.ParseUint(raw, 10, 64)
			base := s.gmailBaseRevision()
			if e != nil || n < base || n-base > uint64(len(s.Mailbox)) || strconv.FormatUint(n, 10) != raw {
				return nil, denied
			}
			start = int(n - base)
		}
		for i, l := range s.Mailbox {
			if i < start {
				continue
			}
			m := l.Message.Summary
			if op == "sync_email_history" {
				label := "INBOX"
				if len(m.From) > 0 && m.From[0].Address == "owner@example.invalid" {
					label = "SENT"
				}
				if want := textField(in, "label_id"); want != "" && want != label {
					continue
				}
				msg := fields{"id": m.ID, "threadId": m.ThreadID, "labelIds": []string{label}}
				rows = append(rows, fields{"id": s.gmailHistory(i + 1), "messagesAdded": []fields{{"message": msg}}, "messages": []fields{msg}})
			} else {
				rows = append(rows, fields{"id": m.ID, "subject": m.Subject, "conversationId": m.ThreadID, "sentDateTime": m.SentAt})
			}
		}
	case "sync_contacts":
		// A sent message is not a contact. Only the authorized record may
		// supply addresses, including before any messages have been sent.
		if p.external != "" {
			seen := map[string]bool{}
			addresses := []fields{}
			for _, k := range []string{"contact_email", "email", "recipient"} {
				value := textField(p.facts.Fields, k)
				if value == "" || seen[value] {
					continue
				}
				parsed, err := mail.ParseAddress(value)
				if err != nil || parsed.Address != value {
					return nil, denied
				}
				seen[value] = true
				addresses = append(addresses, fields{"address": value})
			}
			if len(addresses) > 0 {
				contact := fields{"id": p.external, "emailAddresses": addresses}
				if name := textField(p.facts.Fields, "contact_name"); name != "" {
					contact["displayName"] = name
				}
				rows = append(rows, contact)
			}
		}
	case "sync_drive_file_refs", "sync_onedrive_file_refs":
		if s.Pair == workspace {
			key = "files"
		}
		if p.external != "" {
			name := textField(p.facts.Fields, "file_name")
			if name == "" {
				name = p.label(0)
			}
			mime := textField(p.facts.Fields, "file_mime_type")
			if mime == "" {
				mime = "text/plain"
			}
			modified := textField(p.facts.Fields, "file_modified_at")
			if modified == "" {
				modified = stampAt(s.Clock)
			} else if _, err := time.Parse(time.RFC3339, modified); err != nil {
				return nil, denied
			}
			row := fields{"id": p.external, "name": name}
			if s.Pair == workspace {
				row["mimeType"], row["modifiedTime"] = mime, modified
				if q := textField(in, "query"); q != "" && q != "trashed = false" {
					parts := driveCondition.FindStringSubmatch(q)
					if len(parts) != 4 || (parts[2] == "contains" && parts[1] != "name") {
						return nil, denied
					}
					value := textField(row, parts[1])
					if parts[2] == "=" && value != parts[3] || parts[2] == "contains" && !strings.HasPrefix(value, parts[3]) {
						break
					}
				}
			} else {
				row["file"], row["lastModifiedDateTime"] = fields{"mimeType": mime}, modified
			}
			rows = append(rows, row)
		}
	default:
		return nil, denied
	}
	limit := 100
	if in["limit"] != nil && fmt.Sprint(in["limit"]) != "0" {
		limit = int(minor(in, "limit"))
		if limit < 1 || limit > 1000 {
			return nil, denied
		}
	}
	prefix := digestValue([]any{scope, rows, textField(in, "sync_token"), textField(in, "updated_min"), textField(in, "start_history_id")}) + "."
	offset := 0
	if t := textField(in, token); t != "" {
		if !strings.HasPrefix(t, prefix) {
			return nil, denied
		}
		n, e := strconv.Atoi(strings.TrimPrefix(t, prefix))
		if e != nil || n <= 0 || n >= len(rows) || strconv.Itoa(n) != strings.TrimPrefix(t, prefix) {
			return nil, denied
		}
		offset = n
	}
	end := min(offset+limit, len(rows))
	out := fields{key: rows[offset:end]}
	if end < len(rows) {
		t := prefix + strconv.Itoa(end)
		if s.Pair == graph {
			t = "https://graph.microsoft.com/v1.0/me/" + graphResources[op] + "?$skiptoken=" + t
		}
		out[next] = t
	} else if watermark != "" {
		out["nextSyncToken"] = watermark
	}
	if key == "history" {
		out["historyId"] = s.gmailHistory(len(s.Mailbox))
	}
	return out, nil
}
