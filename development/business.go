package development

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const knowledge = "knowledge_base/http_api"

func (w *wire) document(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Host != host {
		return sdk.HTTPResponse{}, denied
	}
	docs := w.state.collection("documents")
	id := u.Query().Get("doc_id")
	w.observed = true
	if w.op == "analysis_table_catalog" || w.op == "analysis_table_read" {
		if r.Method != "POST" || u.Path != "/v1/kb/analysis/tables/"+strings.TrimPrefix(w.op, "analysis_table_") {
			return sdk.HTTPResponse{}, denied
		}
		in, e := readInput(r.Body)
		if e != nil {
			return sdk.HTTPResponse{}, e
		}
		if w.op == "analysis_table_catalog" {
			docs, _ := in["document_ids"].([]any)
			if len(docs) != 1 || docs[0] != w.project.external {
				return sdk.HTTPResponse{}, denied
			}
		}
		out, e := w.state.knowledgeRead(w.project, w.op, in)
		if e != nil {
			return reply(400, fields{})
		}
		return reply(200, fields{"err_code": 0, "data": out})
	}
	if w.op == "search" || w.op == "fetch" {
		if u.Path != "/v1/kb/"+w.op || r.Method != "POST" {
			return sdk.HTTPResponse{}, denied
		}
		return w.queryDocuments(r.Body)
	}
	if w.op == "document_status" {
		in, err := readInput(r.Body)
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		id = textField(in, "doc_id")
		if docs[id] == nil || docs[id]["scope"] != w.project.external {
			return reply(200, fields{"err_code": 1004})
		}
		return reply(200, fields{"err_code": 0, "data": fields{"doc_id": id, "status": docs[id]["status"]}})
	}
	if id == "" || u.Path != "/v1/kb/kbs/local/documents" {
		return sdk.HTTPResponse{}, denied
	}
	if doc := docs[id]; doc != nil && doc["scope"] != w.project.external {
		return reply(200, fields{"err_code": 1004})
	}
	switch r.Method {
	case "POST":
		if r.Content == nil || r.ContentLength < 1 || r.ContentLength > 32<<20 {
			return sdk.HTTPResponse{}, denied
		}
		hash := sha256.New()
		n, err := io.Copy(hash, io.LimitReader(r.Content, r.ContentLength+1))
		if err != nil || n != r.ContentLength || fmt.Sprintf("%x", hash.Sum(nil)) != r.ContentSHA256 {
			return sdk.HTTPResponse{}, denied
		}
		docs[id] = fields{"doc_id": id, "status": "INDEXED", "scope": w.project.external, "digest": r.ContentSHA256}
		if w.project.external != "" {
			w.state.collection("document_sources")[w.project.external] = fields{"uploaded": true}
		}
		return reply(202, fields{"err_code": 0, "data": fields{"status": "PENDING", "doc_id": id}})
	case "DELETE":
		delete(docs, id)
		return reply(200, fields{"err_code": 0, "data": fields{"doc_id": id}})
	}
	return sdk.HTTPResponse{}, denied
}

func (s *state) books(op string, in fields) (fields, error) {
	verb, resource, _ := strings.Cut(op, "_")
	kind := map[string]string{"customer": "Customer", "invoice": "Invoice", "payment": "Payment"}[strings.TrimSuffix(resource, "s")]
	if kind == "" {
		return nil, denied
	}
	table := s.collection(kind)
	if verb == "list" {
		rows := []fields{}
		for _, key := range slices.Sorted(maps.Keys(table)) {
			rows = append(rows, table[key])
		}
		return bookList(kind, rows, in)
	}
	if in["Balance"] != nil || in["UnappliedAmt"] != nil || in["MetaData"] != nil {
		return nil, denied
	}
	// Advance a single deterministic accounting clock for CDC, including any
	// invoices affected by a payment. Failed scenarios never commit this tick.
	s.Clock++
	if verb == "update" {
		id := textField(in, "Id")
		row := table[id]
		if row == nil || row["SyncToken"] != textField(in, "SyncToken") {
			return nil, denied
		}
		token, err := strconv.Atoi(textField(in, "SyncToken"))
		if err != nil {
			return nil, denied
		}
		updated := maps.Clone(row)
		maps.Copy(updated, in)
		if kind == "Invoice" {
			if err := prepareInvoice(updated, row); err != nil {
				return nil, err
			}
		} else if textField(updated, "DisplayName") == "" {
			return nil, denied
		}
		table[id] = updated
		row = updated
		row["MetaData"] = fields{"LastUpdatedTime": stampAt(s.Clock)}
		row["SyncToken"] = strconv.Itoa(token + 1)
		return fields{kind: row}, nil
	}
	if in["Id"] != nil || in["SyncToken"] != nil {
		return nil, denied
	}
	if kind == "Customer" {
		if textField(in, "DisplayName") == "" {
			return nil, denied
		}
	} else {
		id := textField(objectField(in, "CustomerRef"), "value")
		if s.collection("Customer")[id] == nil {
			return nil, denied
		}
		if kind == "Invoice" {
			if e := prepareInvoice(in, nil); e != nil {
				return nil, e
			}
		} else if e := s.applyReceipt(in); e != nil {
			return nil, e
		}
	}
	s.Sequence++
	id := strconv.FormatInt(s.Sequence, 10)
	in["Id"], in["SyncToken"] = id, "0"
	in["MetaData"] = fields{"LastUpdatedTime": stampAt(s.Clock)}
	table[id] = in
	return fields{kind: in}, nil
}
func (s *state) product(op string, in fields) (fields, error) {
	events := s.collection("analytics")
	if op == "capture_event" {
		if textField(in, "event") == "" || textField(in, "distinct_id") == "" {
			return nil, denied
		}
		if in["timestamp"] == nil {
			in["timestamp"] = time.Unix(s.Clock, 0).UTC().Format(time.RFC3339)
		}
		if _, err := time.Parse(time.RFC3339, textField(in, "timestamp")); err != nil {
			return nil, denied
		}
		id := s.id("event")
		in["id"] = id
		events[id] = in
		return fields{"status": 1}, nil
	}
	limit, offset := num(in, "limit", 0), num(in, "offset", 0)
	if limit < 0 || limit > 1000 || offset < 0 {
		return nil, denied
	}
	if limit == 0 {
		limit = 100
	}
	selected := []fields{}
	bounds := map[string]time.Time{}
	for _, k := range []string{"after", "before"} {
		if in[k] != nil {
			t, e := time.Parse(time.RFC3339, textField(in, k))
			if e != nil {
				return nil, denied
			}
			bounds[k] = t
		}
	}
	for _, e := range events {
		at, err := time.Parse(time.RFC3339, textField(e, "timestamp"))
		if err != nil || in["after"] != nil && !at.After(bounds["after"]) || in["before"] != nil && !at.Before(bounds["before"]) {
			continue
		}
		if in["event"] != nil && in["event"] != e["event"] || in["distinct_id"] != nil && in["distinct_id"] != e["distinct_id"] {
			continue
		}
		selected = append(selected, e)
	}
	// Filter before slicing. Keep the order stable even when timestamps coincide.
	slices.SortFunc(selected, func(a, b fields) int {
		x, _ := time.Parse(time.RFC3339, textField(a, "timestamp"))
		y, _ := time.Parse(time.RFC3339, textField(b, "timestamp"))
		if !x.Equal(y) {
			return y.Compare(x)
		}
		return strings.Compare(textField(b, "id"), textField(a, "id"))
	})
	offset = min(offset, len(selected))
	end := min(len(selected), offset+limit)
	result := fields{"results": selected[offset:end], "next": nil}
	if end < len(selected) {
		query := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(end)}}
		for _, key := range []string{"before", "after", "event", "distinct_id"} {
			if v := textField(in, key); v != "" {
				query.Set(key, v)
			}
		}
		result["next"] = "https://capture.invalid/events/?" + query.Encode()
	}
	return result, nil
}
func (reviews collection) review(op string, in fields, now int64) (fields, error) {

	if op == "reply_review" {
		id := textField(in, "review_id")
		text := textField(in, "reply_text")
		if reviews[id] == nil || text == "" {
			return nil, denied
		}
		result := fields{"replyText": text, "lastEdited": fields{"seconds": strconv.FormatInt(now, 10), "nanos": 0}}
		comments, _ := reviews[id]["comments"].([]any)
		reviews[id]["comments"] = append(comments, fields{"developerComment": fields{"text": text, "lastModified": result["lastEdited"]}})
		return fields{"result": result}, nil
	}
	if in["after"] != nil {
		return nil, denied
	}
	page, err := reviews.page(in)
	return fields{"reviews": page}, err
}
