package httpapi

import (
	"encoding/json"
	connector "github.com/domainry/domainry-connector-sdk"
	"net/url"
	"strings"
	"testing"
)

func TestConnectionNamespaceAppliesToReadsWritesAndStatus(t *testing.T) {
	for _, operation := range []connector.OperationDescriptor{Search.Descriptor(), Fetch.Descriptor(), DocumentStatus.Descriptor(), PutDocument.Descriptor(), DeleteDocument.Descriptor()} {
		t.Run(operation.Key, func(t *testing.T) {
			tr := &recordingTransport{response: connector.HTTPResponse{StatusCode: 200, Body: []byte(`{"err_code":0,"data":{"doc_id":"doc-a","status":"INDEXED","chunks":[]}}`)}}
			a, err := New(tr)
			if err != nil {
				t.Fatal(err)
			}
			q := request(operation, DocumentInput{DocID: "doc-a"})
			if operation.Key == Search.Key {
				q = request(operation, SearchInput{Query: "test", TopK: 1})
			}
			if operation.Key == PutDocument.Key {
				q = putRequest("doc-a", "test.md", []byte("reviewed content"))
			}
			q.Connection.Config["space_id"] = "vesper-support"
			if err := a.(*provider).ValidateConfig(q.Connection); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Call(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			if len(tr.requests) != 1 {
				t.Fatal("namespace operation retried", len(tr.requests))
			}
			r := tr.requests[0]
			if operation.Key == PutDocument.Key || operation.Key == DeleteDocument.Key {
				u, _ := url.Parse(r.URL)
				if u.Query().Get("space_id") != "vesper-support" {
					t.Fatal("write lost host namespace", u)
				}
				if operation.Key == PutDocument.Key && string(r.Body) != "reviewed content" {
					t.Fatal("content changed")
				}
			} else {
				var body map[string]any
				if json.Unmarshal(r.Body, &body) != nil || body["team_id"] != "team" || body["kb_id"] != "bcri" {
					t.Fatal("read lost host scope", body)
				}
				if operation.Key == Search.Key {
					spaces, ok := body["space_ids"].([]any)
					if !ok || len(spaces) != 1 || spaces[0] != "vesper-support" || body["space_id"] != nil {
						t.Fatal("search lost namespace filter", body)
					}
				} else if body["space_id"] != "vesper-support" || body["space_ids"] != nil {
					t.Fatal("document read lost namespace", body)
				}
			}
		})
	}
}
func TestInvalidNamespaceNeverReachesTransport(t *testing.T) {
	for _, space := range []any{"", "../private", "different/space", "space\nother", strings.Repeat("a", 129), nil, 12} {
		tr := &recordingTransport{}
		a, _ := New(tr)
		for _, op := range []connector.OperationDescriptor{Fetch.Descriptor(), PutDocument.Descriptor()} {
			q := request(op, DocumentInput{DocID: "doc-a"})
			if op.Key == PutDocument.Key {
				q = putRequest("doc-a", "test.md", []byte("text"))
			}
			q.Connection.Config["space_id"] = space
			if a.(*provider).ValidateConfig(q.Connection) == nil {
				t.Fatal("invalid namespace configuration accepted", space)
			}
			if _, err := a.Call(t.Context(), q); err == nil || len(tr.requests) != 0 {
				t.Fatal("invalid namespace dispatched", space, err)
			}
		}
	}
}
