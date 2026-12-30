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
