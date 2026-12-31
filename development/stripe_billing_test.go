package development_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestBilling(t *testing.T) {
	b := business{t: t, pair: "payment/stripe"}
	create := func(op, payload string) string {
		t.Helper()
		out := b.run(op, payload, true)
		var x struct{ ID string }
		if json.Unmarshal([]byte(out), &x) != nil || x.ID == "" {
			t.Fatal(out)
		}
		return x.ID
	}
	customer := create("create_customer", `{"name":"Demo"}`)
	customerInput := fmt.Sprintf(`{"customer":%q}`, customer)
	b.run("update_customer", fmt.Sprintf(`{"customer":%q,"name":"Example"}`, customer), true)
	b.run("attach_payment_method", fmt.Sprintf(`{"customer":%q,"payment_method":"pm_dev_1"}`, customer), true)
	b.run("detach_payment_method", `{"payment_method":"pm_dev_1"}`, true)
	b.run("detach_payment_method", `{"payment_method":"pm_dev_1"}`, false)
	for _, op := range []string{"pay_invoice", "void_invoice"} {
		invoice := create("create_invoice", customerInput)
		input := fmt.Sprintf(`{"invoice":%q}`, invoice)
		b.run(op, input, false)
		create("create_invoice_item", fmt.Sprintf(`{"customer":%q,"invoice":%q,"amount":12500,"currency":"usd"}`, customer, invoice))
		b.run("finalize_invoice", input, true)
		b.run(op, input, true)
		b.run(op, input, false)
	}
	pi := create("create_payment_intent", `{"amount":1000,"currency":"usd"}`)
	input := fmt.Sprintf(`{"payment_intent":%q,"amount_to_capture":600}`, pi)
	b.run("capture_payment_intent", input, false)
	b.change("authorize", pi, true)
	b.run("capture_payment_intent", input, true)
	b.run("create_refund", fmt.Sprintf(`{"payment_intent":%q,"amount":601}`, pi), false)
	b.change("dispute", pi, true)
	var disputes struct{ Data []struct{ ID string } }
	if json.Unmarshal([]byte(b.run("list_disputes", "{}", true)), &disputes) != nil || len(disputes.Data) != 1 {
		t.Fatal("missing dispute")
	}
	id := disputes.Data[0].ID
	b.run("update_dispute", fmt.Sprintf(`{"dispute":%q,"submit":true}`, id), true)
	b.change("fail", id, true)
	id = create("create_payout", `{"amount":1500,"currency":"usd"}`)
	b.change("succeed", id, true)
	if !strings.Contains(b.run("list_payouts", "{}", true), "paid") {
		t.Fatal("missing payout")
	}
	b.run("retrieve_connect_account", `{"account":"acct_dev_demo"}`, true)
	b.run("create_connect_account_link", `{"account":"acct_dev_demo","return_url":"https://example.invalid","refresh_url":"https://example.invalid"}`, true)
	b.run("process_card_payment", `{"amount":120,"currency":"usd","payment_method":"pm_dev_approved"}`, true)
	b.run("process_card_payment", `{"amount":120,"currency":"usd","payment_method":"unregistered"}`, false)
}

func TestConnectRestrictedUntilOnboarding(t *testing.T) {
	b := business{t: t, pair: "payment/stripe"}
	flags := func(id string, enabled, submitted bool) {
		t.Helper()
		out := b.run("retrieve_connect_account", fmt.Sprintf(`{"account":%q}`, id), true)
		var v map[string]any
		if json.Unmarshal([]byte(out), &v) != nil || v["id"] != id || v["charges_enabled"] != enabled || v["payouts_enabled"] != enabled || v["details_submitted"] != submitted {
			t.Fatal(out)
		}
	}
	const id = "acct_dev_north"
	const link = `{"account":"acct_dev_north","return_url":"https://example.invalid","refresh_url":"https://example.invalid"}`
	flags(id, false, false)
	b.change("succeed", id, false)
	b.run("create_connect_account_link", link, true)
	flags(id, false, false)
	b.change("fail", id, true)
	flags(id, false, true)
	b.run("create_connect_account_link", link, true)
	b.change("succeed", id, true)
	flags(id, true, true)
	flags("acct_dev_south", false, false)
	b.change("fail", id, false)
	b.run("retrieve_connect_account", `{"account":"acct_other"}`, false)
}

func TestSettlementJournalAdjustments(t *testing.T) {
	b := business{t: t, pair: "payment/stripe"}
	type line struct {
		Source, ID, Currency string
		Amount, Net, Fee     int64
	}
	create := func(op string) string {
		t.Helper()
		var v line
		if json.Unmarshal([]byte(b.run(op, `{"amount":375,"currency":"usd"}`, true)), &v) != nil || v.ID == "" {
			t.Fatal(op)
		}
		return v.ID
	}
	check := func(source string, want int, sum int64) {
		t.Helper()
		var entries struct{ Data []line }
		if json.Unmarshal([]byte(b.run("list_balance_transactions", fmt.Sprintf(`{"source":%q}`, source), true)), &entries) != nil || len(entries.Data) != want {
			t.Fatal(entries)
		}
		ids := map[string]bool{}
		for _, row := range entries.Data {
			if row.ID == "" || ids[row.ID] || row.Source != source || row.Currency != "usd" || row.Net != row.Amount || row.Fee != 0 {
				t.Fatal(row)
			}
			ids[row.ID] = true
			sum -= row.Net
		}
		if sum != 0 {
			t.Fatal("journal mismatch", sum)
		}
	}
	for _, action := range []string{"succeed", "fail"} {
		id := create("create_payout")
		check(id, 0, 0)
		b.change(action, id, true)
		b.change(action, id, false)
		if action == "succeed" {
			check(id, 1, -375)
		} else {
			check(id, 0, 0)
		}
		pi := create("create_payment_intent")
		b.change("succeed", pi, true)
		b.change("dispute", pi, true)
		var disputes struct{ Data []line }
		if json.Unmarshal([]byte(b.run("list_disputes", fmt.Sprintf(`{"payment_intent":%q}`, pi), true)), &disputes) != nil || len(disputes.Data) != 1 {
			t.Fatal(disputes)
		}
		d := disputes.Data[0].ID
		check(d, 1, -375)
		b.run("update_dispute", fmt.Sprintf(`{"dispute":%q,"submit":true}`, d), true)
		b.change(action, d, true)
		b.change(action, d, false)
		if action == "succeed" {
			check(d, 2, 0)
		} else {
			check(d, 1, -375)
		}
	}
}
