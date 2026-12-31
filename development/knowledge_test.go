package development_test

import (
	"crypto/sha256"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

func TestKnowledgeAuthorizedIndex(t *testing.T) {
	const body = "Sample water at dawn"
	const title = "Wetlands"
	const pair = "knowledge_base/http_api"
	m := new(memory)
	a, err := dev.BindProject(constructors[pair], "", strings.Replace(academy, `"amount":"integer"`, `"document_text":"text"`, 1))(m)
	if err != nil {
		t.Fatal(err)
	}
	c := sdk.Connection{Key: "demo", TenantID: "tenant", ConnectorKey: "knowledge_base", ProviderKey: "http_api", Config: map[string]any{"development_profile": "offline-v1"}}
	record, content := "course-a", body
	call := func(op, input string, success bool) string {
		t.Helper()
		projected := content
		if len(content) > 512 {
			projected = fmt.Sprintf("document-sha256:%x", sha256.Sum256([]byte(content)))
		}
		ctx, e := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Object: "course", Record: record, Action: "course.library", Fields: map[string]any{"title": title, "document_text": projected}})
		if e != nil {
			t.Fatal(e)
		}
		if len(content) > 512 {
			ctx, e = dev.WithDocumentText(ctx, c.TenantID, c.Key, content)
			if e != nil {
				t.Fatal(e)
			}
		}
		for _, o := range a.Descriptor().Operations {
			if o.Key != op {
				continue
			}
			r := sdk.CallRequest{ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, OperationKey: op, Mode: o.Mode, ContractSHA256: o.ContractSHA256, Connection: c, RequestRef: "op-" + op, Principal: sdk.Principal{TenantID: c.TenantID, IsAuthenticated: true, UserID: "tester"}, Payload: []byte(input)}
			if op == "put_document" {
				r.Content = strings.NewReader(content)
				r.ContentLength = int64(len(content))
				r.ContentSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
				r.ContentType = "application/octet-stream"
				r.Payload = []byte(fmt.Sprintf(`{"doc_id":"doc-1","filename":"field.txt","bytes":%d,"sha256":%q}`, r.ContentLength, r.ContentSHA256))
			}
			out, err := m.checkedRead(t, ctx, a, r)
			if (err == nil) != success {
				t.Fatal(op, err, string(out.Payload))
			}
			return string(out.Payload)
		}
		t.Fatal(op)
		return ""
	}
	const doc = `{"doc_id":"doc-1"}`
	const search = `{"query":"dawn"}`
	check := func(got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Fatalf("%s missing %s", got, want)
		}
	}
	check(call("search", `{"query":"Wetlands"}`, true), title)
	call("put_document", "", true)
	check(call("document_status", doc, true), "INDEXED")
	check(call("search", search, true), body)
	check(call("fetch", doc, true), body)
	for _, s := range []string{call("search", `{"query":"water","result_content":"metadata"}`, true), call("fetch", `{"doc_id":"doc-1","result_content":"metadata"}`, true)} {
		check(s, "doc-1")
		if strings.Contains(s, body) {
			t.Fatal("metadata leaked content")
		}
	}
	call("search", `{"query":"water","top_k":21}`, false)
	record = "course-b"
	content = "Forest notes"
	check(call("search", search, true), `"hits":[]`)
	call("fetch", doc, false)
	call("delete_document", doc, false)
	call("put_document", "", false)
	record = "course-a"
	content = "Different notes"
	call("fetch", doc, false)
	call("put_document", "", true)
	check(call("search", search, true), `"hits":[]`)
	check(call("fetch", doc, true), content)
	call("delete_document", doc, true)
	check(call("search", `{"query":"Wetlands"}`, true), `"hits":[]`)
	call("fetch", doc, false)
	content = strings.Repeat("雨量与水位", 900) + "dawn"
	call("put_document", "", true)
	check(call("search", search, true), content)
	check(call("fetch", doc, true), content)
	original := content
	content = content + " revised"
	call("fetch", doc, false)
	content = original
	call("delete_document", doc, true)
	call("fetch", doc, false)
	if strings.Contains(string(m.data), body) || strings.Contains(string(m.data), content) {
		t.Fatal("attachment persisted")
	}
}

func TestDocumentTextBinding(t *testing.T) {
	text := strings.Repeat("文", 700)
	f := sdk.DevelopmentProjection{Object: "course", Record: "r1", Action: "course.read", Fields: map[string]any{"document_text": fmt.Sprintf("document-sha256:%x", sha256.Sum256([]byte(text)))}}
	ctx, e := sdk.WithDevelopmentProjection(t.Context(), f)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = dev.WithDocumentText(ctx, "tenant", "demo", text+"other"); e == nil {
		t.Fatal("changed revision accepted")
	}
	ctx, e = dev.WithDocumentText(ctx, "tenant", "demo", text)
	if e != nil {
		t.Fatal(e)
	}
	const pair = "knowledge_base/http_api"
	a, e := dev.BindProject(constructors[pair], "", strings.Replace(academy, `"amount":"integer"`, `"document_text":"text"`, 1))(new(memory))
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range a.Descriptor().Operations {
		if op.Key != "search" {
			continue
		}
		c := sdk.Connection{Key: "demo", TenantID: "mismatch", ConnectorKey: op.ConnectorKey, ProviderKey: op.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}
		r := sdk.CallRequest{Connection: c, Principal: sdk.Principal{TenantID: c.TenantID, UserID: "operator", IsAuthenticated: true}, RequestRef: "read", OperationKey: op.Key, ContractSHA256: op.ContractSHA256, Mode: op.Mode, ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Payload: []byte(`{"query":"文"}`)}
		if _, e = a.Call(ctx, r); e == nil {
			t.Fatal("cross-tenant text")
		}
		r.Connection.TenantID = "tenant"
		r.Principal.TenantID = "tenant"
		if _, e = a.Call(ctx, r); e != nil {
			t.Fatal(e)
		}
		f.Record = "other"
		changed, e := sdk.WithDevelopmentProjection(ctx, f)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = a.Call(changed, r); e == nil {
			t.Fatal("cross-record text")
		}
		return
	}
	t.Fatal("missing search")
}
