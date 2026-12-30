package development

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"maps"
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
	switch kind {
	case "payment_intent.succeeded":
		amount, typ = p.Received, "charge"
	case "invoice.paid":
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
	journal[id] = fields{"object": "balance_transaction", "id": id, "source": p.ID, "amount": amount, "fee": 0, "net": amount, "currency": p.Currency, "created": s.Clock, "type": typ, "status": "available", "available_on": s.Clock}
}
func (s *state) balance(in fields) (fields, error) {
	for k := range in {
		if !slices.Contains([]string{"type", "source", "payout", "starting_after", "ending_before", "limit"}, k) {
			return nil, denied
		}
	}
	rows := []fields{}
	for _, x := range s.collection("balance") {
		if in["type"] != nil && x["type"] != in["type"] || in["source"] != nil && x["source"] != in["source"] {
			continue
		}
		if in["payout"] != nil {
			return nil, denied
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
		id = o.Key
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
	out := fields{"provider": "http_api", "kb_id": "local"}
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
		limit := minor(in, "limit")
		offset, err := strconv.Atoi(fmt.Sprint(in["offset"]))
		if len(names) == 0 || limit == 0 || limit > 1000 || err != nil || offset < 0 {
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
		if offset == 0 {
			rows = append(rows, values)
		}
		maps.Copy(out, meta)
		out["fields"] = names
		out["rows"] = rows
		out["offset"] = offset
		out["next_offset"] = nil
		out["content_sha256"] = digestValue(rows)
	default:
		hit := fields{"doc_id": id, "title": p.label(0), "content": p.label(0)}
		data := fields{}
		if op == "fetch" {
			if textField(in, "doc_id") != id {
				return nil, denied
			}
			data = hit
		} else {
			q := textField(in, "query")
			if q == "" {
				return nil, denied
			}
			hits := []fields{}
			if matches(p.label(0), q) {
				hits = append(hits, hit)
			}
			data["hits"] = hits
		}
		out["result"] = fields{"err_code": 0, "data": data}
	}
	return out, nil
}

func (s *state) syncResources(p projectData, op string, in fields, c sdk.Connection) (fields, error) {
	rows := []fields{}
	key := "value"
	token := "skip_token"
	next := "@odata.nextLink"
	scope := fingerprint(strings.Join([]string{c.TenantID, c.Key, op, p.external, textField(in, "calendar_id"), textField(in, "query")}, "/"))
	if s.Pair == workspace {
		key = "items"
		token = "page_token"
		next = "nextPageToken"
	}
	var watermark string
	switch op {
	case "sync_calendar":
		cal := textField(in, "calendar_id")
		if cal == "" {
			cal = "primary"
		}
		table := s.Calendars[cal]
		for _, k := range slices.Sorted(maps.Keys(table)) {
			rows = append(rows, fields(table[k]))
		}
		if s.Pair == workspace {
			if raw := textField(in, "updated_min"); raw != "" {
				since, err := time.Parse(time.RFC3339, raw)
				if err != nil || in["sync_token"] != nil {
					return nil, denied
				}
				if since.Unix() > s.Clock {
					rows = []fields{}
				}
			}
			watermark = scope + "." + digestValue(rows)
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
			if len(rev) >= 32 && rev[watermark] == nil {
				return nil, sdk.PermanentError("development.sync_reset_required", denied)
			}
			rev[watermark] = snapshot
		}
	case "sync_email_history", "sync_outlook_mail":
		start := 0
		if op == "sync_email_history" {
			key = "history"
			n, e := strconv.Atoi(textField(in, "start_history_id"))
			if e != nil || n < 1 || n > len(s.Mailbox)+1 {
				return nil, denied
			}
			start = n - 1
		}
		for i, l := range s.Mailbox {
			if i < start {
				continue
			}
			m := l.Message.Summary
			if op == "sync_email_history" {
				msg := fields{"id": m.ID, "threadId": m.ThreadID}
				rows = append(rows, fields{"id": strconv.Itoa(i + 2), "messagesAdded": []fields{{"message": msg}}, "messages": []fields{msg}})
			} else {
				rows = append(rows, fields{"id": m.ID, "subject": m.Subject, "conversationId": m.ThreadID, "sentDateTime": m.SentAt})
			}
		}
	case "sync_contacts":
		seen := map[string]bool{}
		for _, l := range s.Mailbox {
			for _, a := range l.Message.Summary.To {
				if !seen[a.Address] {
					rows = append(rows, fields{"id": fingerprint(a.Address), "emailAddresses": []fields{{"address": a.Address}}})
					seen[a.Address] = true
				}
			}
		}
	case "sync_drive_file_refs", "sync_onedrive_file_refs":
		if s.Pair == workspace {
			key = "files"
		}
		if p.external != "" {
			rows = append(rows, fields{"id": p.external, "name": p.label(0), "mimeType": "text/plain", "modifiedTime": stampAt(s.Clock)})
		}
	default:
		return nil, denied
	}
	limit := 100
	if in["limit"] != nil {
		limit = int(minor(in, "limit"))
		if limit < 1 || limit > 1000 {
			return nil, denied
		}
	}
	prefix := scope + "." + fingerprint(digestValue(rows)) + "."
	offset := 0
	if t := textField(in, token); t != "" {
		if !strings.HasPrefix(t, prefix) {
			return nil, denied
		}
		n, e := strconv.Atoi(strings.TrimPrefix(t, prefix))
		if e != nil || n < 0 || n >= len(rows) {
			return nil, denied
		}
		offset = n
	}
	end := min(offset+limit, len(rows))
	out := fields{key: rows[offset:end]}
	if end < len(rows) {
		t := prefix + strconv.Itoa(end)
		if s.Pair == graph {
			t = "https://graph.microsoft.com/v1.0/me/" + map[string]string{"sync_calendar": "events", "sync_outlook_mail": "messages", "sync_contacts": "contacts", "sync_onedrive_file_refs": "drive/root/children"}[op] + "?$skiptoken=" + t
		}
		out[next] = t
	} else if watermark != "" {
		out["nextSyncToken"] = watermark
	}
	if key == "history" {
		out["historyId"] = strconv.Itoa(len(s.Mailbox) + 1)
	}
	return out, nil
}
