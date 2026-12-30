package development

import (
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/url"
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
	if w.op == "document_status" {
		in, err := readInput(r.Body)
		if err != nil {
			return sdk.HTTPResponse{}, err
		}
		id = textField(in, "doc_id")
		if docs[id] == nil {
			return reply(200, fields{"err_code": 1004})
		}
		return reply(200, fields{"err_code": 0, "data": docs[id]})
	}
	if id == "" || u.Path != "/v1/kb/kbs/local/documents" {
		return sdk.HTTPResponse{}, denied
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
		docs[id] = fields{"doc_id": id, "status": "INDEXED"}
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
		if in["changed_since"] != nil {
			since, e := time.Parse(time.RFC3339, textField(in, "changed_since"))
			if e != nil {
				return nil, denied
			}
			filtered := collection{}
			for id, row := range table {
				at, e := time.Parse(time.RFC3339, textField(objectField(row, "MetaData"), "LastUpdatedTime"))
				if e == nil && at.After(since) {
					filtered[id] = row
				}
			}
			table = filtered
		}
		page, err := table.page(in)
		if err != nil {
			return nil, err
		}
		return fields{"QueryResponse": fields{kind: page, "startPosition": 1, "maxResults": len(page)}}, nil
	}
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
		maps.Copy(row, in)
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
			lines, _ := in["Line"].([]any)
			if len(lines) == 0 {
				return nil, denied
			}
		} else {
			amount, err := strconv.ParseFloat(fmt.Sprint(in["TotalAmt"]), 64)
			if err != nil || !(amount > 0) || amount > 1e12 {
				return nil, denied
			}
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
	selected := collection{}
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
	for id, e := range events {
		at, err := time.Parse(time.RFC3339, textField(e, "timestamp"))
		if err != nil || in["after"] != nil && !at.After(bounds["after"]) || in["before"] != nil && !at.Before(bounds["before"]) {
			continue
		}
		if in["event"] != nil && in["event"] != e["event"] || in["distinct_id"] != nil && in["distinct_id"] != e["distinct_id"] {
			continue
		}
		selected[id] = e
	}
	rows, err := selected.page(in)
	return fields{"results": rows, "next": nil}, err
}
func (s *state) review(op string, in fields) (fields, error) {
	reviews := s.collection("reviews")
	if op == "reply_review" {
		id := textField(in, "review_id")
		text := textField(in, "reply_text")
		if reviews[id] == nil || text == "" {
			return nil, denied
		}
		result := fields{"replyText": text, "lastEdited": fields{"seconds": strconv.FormatInt(s.Clock, 10), "nanos": 0}}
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
