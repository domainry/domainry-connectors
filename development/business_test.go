package development_test

import (
	"crypto/sha256"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

func TestBusinessRecords(t *testing.T) {
	b := business{t: t, pair: "accounting/quickbooks"}
	b.run("create_customer", `{"DisplayName":"Demo"}`, true)
	b.run("update_customer", `{"Id":"1","SyncToken":"0","DisplayName":"Local"}`, true)
	b.run("update_customer", `{"Id":"1","SyncToken":"0","DisplayName":"Stale"}`, false)
	if !strings.Contains(b.run("list_customers", "{}", true), "Local") {
		t.Fatal("stale")
	}
	b.run("create_invoice", `{"CustomerRef":{"value":"1"},"Line":[{"Amount":120}]}`, true)
	b.run("update_invoice", `{"Id":"2","SyncToken":"0","PrivateNote":"local"}`, true)
	b.run("create_payment", `{"CustomerRef":{"value":"1"},"TotalAmt":120}`, true)
	b.run("create_payment", `{"CustomerRef":{"value":"93"},"TotalAmt":120}`, false)
	b = business{t: t, pair: "product_event/posthog"}
	b.run("capture_event", `{"event":"register","distinct_id":"A"}`, true)
	if strings.Contains(b.run("list_events", `{"distinct_id":"B"}`, true), "register") || !strings.Contains(b.run("list_events", "{}", true), "register") {
		t.Fatal("filter")
	}
	b = business{t: t, pair: "app_review/google_play_console"}
	req := `{"review_id":"r","reply_text":"Thanks"}`
	b.run("reply_review", req, false)
	a, e := dev.Bind(constructors[b.pair])(&b.m)
	if e != nil {
		t.Fatal(e)
	}
	if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"review","review":{"reviewId":"r","comments":[]}}`)); err != nil {
		t.Fatal(err)
	}
	b.run("reply_review", req, true)
	if !strings.Contains(b.run("list_reviews", "{}", true), "Thanks") {
		t.Fatal("reply")
	}
}

func TestKnowledge(t *testing.T) {
	m := new(memory)
	a, err := dev.Bind(constructors["knowledge_base/http_api"])(m)
	if err != nil {
		t.Fatal(err)
	}
	call := func(op, data string, valid bool) string {
		t.Helper()
		for _, o := range a.Descriptor().Operations {
			if o.Key != op {
				continue
			}
			c := sdk.Connection{Key: "kb", TenantID: "demo", ConnectorKey: o.ConnectorKey, ProviderKey: o.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}
			r := sdk.CallRequest{ConnectorKey: o.ConnectorKey, ProviderKey: o.ProviderKey, OperationKey: o.Key, ContractSHA256: o.ContractSHA256, Mode: o.Mode, Connection: c, RequestRef: "test", Principal: sdk.Principal{TenantID: c.TenantID, UserID: "demo", IsAuthenticated: true}, Payload: []byte(`{"doc_id":"doc-1"}`)}
			if op == "put_document" {
				hash := fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))
				r.Content = strings.NewReader(data)
				r.ContentLength = 5
				r.ContentSHA256 = hash
				r.ContentType = "application/octet-stream"
				r.Payload = []byte(fmt.Sprintf(`{"doc_id":"doc-1","filename":"a.txt","bytes":5,"sha256":%q}`, hash))
			}
			out, err := a.Call(t.Context(), r)
			if (err == nil) != valid {
				t.Fatal(op, err)
			}
			if err == nil {
				t.Log("executed", "knowledge_base/http_api", op)
			}
			return string(out.Payload)
		}
		t.Fatal(op)
		return ""
	}
	call("put_document", "wrong", false)
	call("put_document", "hello", true)
	if !strings.Contains(call("document_status", "", true), "INDEXED") || strings.Contains(string(m.data), "hello") {
		t.Fatal("bad status")
	}
	call("delete_document", "", true)
	if !strings.Contains(call("document_status", "", true), `"exists":false`) {
		t.Fatal("document survived deletion")
	}
}
