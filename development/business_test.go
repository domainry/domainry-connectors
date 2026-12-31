package development_test

import (
	"crypto/sha256"
	"encoding/json"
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

func TestBookSettlementAndReplay(t *testing.T) {
	b := business{t: t, pair: "accounting/quickbooks"}
	b.run("create_customer", `{"DisplayName":"North"}`, true)
	b.run("create_customer", `{"DisplayName":"South"}`, true)
	b.run("create_invoice", `{"CustomerRef":{"value":"1"},"Line":[{"Amount":10.01},{"Amount":0.09}]}`, true)
	b.run("create_invoice", `{"CustomerRef":{"value":"1"},"Line":[{"Amount":0.001}]}`, false)
	call := func(customer, amount string, ok bool) {
		t.Helper()
		b.run("create_payment", fmt.Sprintf(`{"CustomerRef":{"value":%q},"TotalAmt":%s,"Line":[{"Amount":%s,"LinkedTxn":[{"TxnId":"3","TxnType":"Invoice"}]}]}`, customer, amount, amount), ok)
	}
	call("2", "2.55", false)
	call("1", "2.55", true)
	check := func(want float64, version string) {
		t.Helper()
		out := b.run("list_invoices", `{"limit":1000}`, true)
		var data struct {
			QueryResponse struct {
				Invoice []struct {
					Balance, TotalAmt float64
					SyncToken         string
				}
			}
		}
		if json.Unmarshal([]byte(out), &data) != nil || len(data.QueryResponse.Invoice) != 1 {
			t.Fatal(out)
		}
		x := data.QueryResponse.Invoice[0]
		if x.TotalAmt != 10.1 || x.Balance != want || x.SyncToken != version {
			t.Fatal(out)
		}
	}
	check(7.55, "1")
	call("1", "7.56", false)
	b.run("update_invoice", `{"Id":"3","SyncToken":"0","PrivateNote":"stale"}`, false)
	b.run("update_invoice", `{"Id":"3","SyncToken":"1","Line":[{"Amount":2}]}`, false)
	b.run("create_payment", `{"CustomerRef":{"value":"1"},"TotalAmt":3,"Line":[{"Amount":1,"LinkedTxn":[{"TxnId":"3","TxnType":"Invoice"}]},{"Amount":2,"LinkedTxn":[{"TxnId":"9","TxnType":"Invoice"}]}]}`, false)
	check(7.55, "1")
	const query = `{"entities":"Invoice,Payment","changed_since":"2026-01-01T00:00:03Z"}`
	delta := b.run("cdc_sync", query, true)
	if delta != b.run("cdc_sync", query, true) || !strings.Contains(delta, "7.55") {
		t.Fatal(delta)
	}
	call("1", "7.55", true)
	check(0, "2")
	call("1", "0.01", false)
	if !strings.Contains(b.run("list_invoices", `{"changed_since":"2026-01-01T00:00:05Z"}`, true), "10.1") {
		t.Fatal("inclusive cutoff lost invoice")
	}
	if strings.Contains(b.run("list_accounts", `{"limit":1}`, true), "Receivables") {
		t.Fatal("limit ignored")
	}
	b.run("list_tax_codes", `{"limit":1001}`, false)
	const entry = `{"batch_key":"b","entry_key":"sale","transaction_date":"2026-01-01","currency":"JPY","lines":[{"side":"debit","account_id":"101","tax_code":"2","amount":250},{"side":"credit","account_id":"102","tax_code":"2","amount":250}]}`
	b.run("create_journal_entry", strings.Replace(entry, "101", "999", 1), false)
	b.run("create_journal_entry", entry, true)
	reversal := strings.NewReplacer("sale", "reversal", "101", "102", "102", "101").Replace(entry)
	b.run("create_journal_entry", reversal, false)
	build := constructors[b.pair]
	if _, err := b.m.callWithRef(t, build, dev.Bind(build), "create_journal_entry", reversal, "reversal"); err != nil {
		t.Fatal(err)
	}
}

func TestBookJournalCDC(t *testing.T) {
	b := business{t: t, pair: "accounting/quickbooks"}
	if out := b.run("list_tax_codes", "{}", true); !strings.Contains(out, `"Id":"2"`) {
		t.Fatal(out)
	}
	const entry = `{"batch_key":"b","entry_key":"sale","transaction_date":"2026-01-01","currency":"JPY","lines":[{"side":"debit","account_id":"101","tax_code":"2","amount":250},{"side":"credit","account_id":"102","tax_code":"2","amount":250}]}`
	const op = "create_journal_entry"
	build := constructors[b.pair]
	send := func(ref, body string) string {
		t.Helper()
		out, err := b.m.callWithRef(t, build, dev.Bind(build), op, body, ref)
		if err != nil || !strings.HasPrefix(out.ResponseRef, "quickbooks:journal_entry:") {
			t.Fatal(out.ResponseRef, err)
		}
		return strings.TrimPrefix(out.ResponseRef, "quickbooks:journal_entry:")
	}
	type line struct {
		Amount                 int64
		JournalEntryLineDetail struct {
			PostingType string
			AccountRef  struct {
				Value string `json:"value"`
			}
		}
	}
	type row struct {
		Id, SyncToken, TxnDate string
		Line                   []line
	}
	delta := func(b *business, since string) ([]row, string) {
		t.Helper()
		query := fmt.Sprintf(`{"entities":"JournalEntry","changed_since":%q}`, since)
		out := b.run("cdc_sync", query, true)
		var v struct {
			Time        string
			CDCResponse []struct {
				QueryResponse []struct {
					JournalEntry []row
					MaxResults   int
				}
			}
		}
		if out != b.run("cdc_sync", query, true) || json.Unmarshal([]byte(out), &v) != nil || len(v.CDCResponse) != 1 || len(v.CDCResponse[0].QueryResponse) != 1 {
			t.Fatal(out)
		}
		q := v.CDCResponse[0].QueryResponse[0]
		if q.MaxResults != len(q.JournalEntry) {
			t.Fatal(out)
		}
		return q.JournalEntry, v.Time
	}
	const start = "2026-01-01T00:00:00Z"
	if rows, _ := delta(&b, start); len(rows) != 0 {
		t.Fatal(rows)
	}
	b.run(op, strings.Replace(entry, `"tax_code":"2"`, `"tax_code":"3"`, 1), false)
	sale := send("request", entry)
	rows, mark := delta(&b, start)
	if len(rows) != 1 || rows[0].Id != sale || rows[0].SyncToken != "0" || rows[0].TxnDate != "2026-01-01" {
		t.Fatal(rows)
	}
	if send("request", entry) != sale {
		t.Fatal("changed receipt")
	}
	b.run(op, strings.ReplaceAll(entry, "250", "350"), false)
	if rows, now := delta(&b, mark); len(rows) != 0 || now != mark {
		t.Fatal(rows, now)
	}
	reversed := send("reverse", strings.NewReplacer("sale", "reverse", "101", "102", "102", "101").Replace(entry))
	if rows, _ := delta(&b, mark); len(rows) != 1 || rows[0].Id != reversed || sale == reversed {
		t.Fatal(rows)
	}
	rows, _ = delta(&b, start)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	balances := map[string]int64{}
	for _, x := range rows {
		if len(x.Line) != 2 {
			t.Fatal(x)
		}
		for _, l := range x.Line {
			d := l.JournalEntryLineDetail
			if l.Amount != 250 {
				t.Fatal(l)
			}
			switch d.PostingType {
			case "Debit":
				balances[d.AccountRef.Value] += l.Amount
			case "Credit":
				balances[d.AccountRef.Value] -= l.Amount
			default:
				t.Fatal(l)
			}
		}
		if x.Id == sale && x.Line[0].JournalEntryLineDetail.AccountRef.Value != "101" {
			t.Fatal(x)
		}
	}
	if len(balances) != 2 || balances["101"] != 0 || balances["102"] != 0 {
		t.Fatal(balances)
	}
	other := business{t: t, pair: b.pair}
	if rows, _ := delta(&other, start); len(rows) != 0 {
		t.Fatal("crossed books")
	}
}

func TestCaptureOnlyBooks(t *testing.T) {
	const entry = `{"batch_key":"b","entry_key":"e","currency":"JPY","transaction_date":"2026-01-01","lines":[{"side":"debit","amount":1000,"account_id":"1","tax_code":"2"},{"side":"credit","amount":1000,"account_id":"2","tax_code":"2"}]}`
	for _, pair := range []string{"accounting/freee", "accounting/money_forward"} {
		b := business{t: t, pair: pair}
		const op = "create_journal_entry"
		for _, bad := range []string{strings.Replace(entry, `"account_id":"1"`, `"account_id":"101"`, 1), strings.Replace(entry, `"tax_code":"2"`, `"tax_code":"9"`, 1), strings.Replace(entry, "1000", "1001", 1)} {
			b.run(op, bad, false)
		}
		if pair == "accounting/freee" {
			b.run(op, strings.Replace(entry, `"side":"debit"`, `"side":"debit","department_id":"bad"`, 1), false)
		}
		b.run(op, entry, true)
		if strings.Contains(string(b.m.data), "JournalEntry") {
			t.Fatal("capture created ledger")
		}
	}
}
