package development_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"github.com/domainry/domainry-connectors/providers/payment/stripe"
)

type controller interface {
	ChangeScenario(context.Context, string, []byte) error
	SignScenarioEvent(context.Context, []byte, string, time.Time) ([]byte, map[string][]string, error)
}

func TestStripeCycle(t *testing.T) {
	m := new(memory)
	a, err := dev.Bind(stripe.New)(m)
	if err != nil {
		t.Fatal(err)
	}
	c := a.(controller)
	command := func(action string) {
		t.Helper()
		if err := c.ChangeScenario(t.Context(), "demo", []byte(action)); err != nil {
			t.Fatal(action, err)
		}
	}
	call := func(op, body string) map[string]any {
		t.Helper()
		result, err := m.call(t, stripe.New, op, body)
		if err != nil {
			t.Fatal(op, err)
		}
		var x map[string]any
		if err := json.Unmarshal(result.Payload, &x); err != nil {
			t.Fatal(err)
		}
		return x
	}
	command(`{"action":"price","id":"price_order","amount":12900,"currency":"CNY"}`)
	session := call("create_checkout_session", `{"price":"price_order","mode":"payment","client_reference_id":"O-108"}`)
	if session["amount_total"] != float64(12900) || session["client_reference_id"] != "O-108" {
		t.Fatal(session)
	}
	move := func(action string, id any) { t.Helper(); command(fmt.Sprintf(`{"action":"%s","id":"%s"}`, action, id)) }
	move("fail", session["id"])
	move("succeed", session["id"])
	var st struct {
		Payments struct{ Records map[string]map[string]any }
		Events   []struct{ ID, Type string }
	}
	read := func() {
		st.Payments.Records = nil
		if err := json.Unmarshal(m.data, &st); err != nil {
			t.Fatal(err)
		}
	}
	read()
	pi := st.Payments.Records[session["id"].(string)]["payment_intent"]
	if call("retrieve_payment_intent", fmt.Sprintf(`{"payment_intent":"%s"}`, pi))["status"] != "succeeded" {
		t.Fatal("payment not recorded")
	}
	refund := fmt.Sprintf(`{"payment_intent":"%s","amount":9000}`, pi)
	call("create_refund", refund)
	if _, err := m.call(t, stripe.New, "create_refund", refund); err == nil {
		t.Fatal("over-refund accepted")
	}
	command(`{"action":"price","id":"price_month","amount":1000,"currency":"usd","recurring":true}`)
	customer := call("create_customer", `{"name":"example"}`)
	sub := call("create_subscription", fmt.Sprintf(`{"customer":"%s","price":"price_month"}`, customer["id"]))["id"].(string)
	move("succeed", sub)
	command(`{"action":"advance","seconds":2678400}`)
	move("fail", sub)
	read()
	if st.Payments.Records[sub]["status"] != "past_due" {
		t.Fatal("renewal failure")
	}
	invoice := st.Payments.Records[sub]["latest_invoice"]
	move("succeed", sub)
	read()
	if st.Payments.Records[sub]["status"] != "active" || st.Payments.Records[sub]["latest_invoice"] != invoice {
		t.Fatal("retry changed invoice")
	}
	call("cancel_subscription", fmt.Sprintf(`{"subscription":"%s"}`, sub))
	read()
	if st.Payments.Records[sub]["status"] != "canceled" {
		t.Fatal("cancel")
	}
	var types []string
	for _, e := range st.Events {
		types = append(types, e.Type)
		now := time.Now()
		body, headers, err := c.SignScenarioEvent(t.Context(), m.data, e.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		req := sdk.VerifyWebhookRequest{Connection: sdk.Connection{Key: "demo", TenantID: "t", ConnectorKey: "payment", ProviderKey: "stripe", Config: map[string]any{"development_profile": "offline-v1"}}, Body: body, Headers: headers, ReceivedAt: now}
		val, err := a.(sdk.WebhookVerifier).VerifyWebhook(t.Context(), req)
		if err != nil || val.ExternalID != e.ID || val.EventType != e.Type || !val.Security.SignatureVerified {
			t.Fatal(e, err)
		}
		if e.Type == "checkout.session.completed" && !bytes.Contains(body, []byte("O-108")) {
			t.Fatal("order identity lost")
		}
		req.Body = append(body, ' ')
		if _, err := a.(sdk.WebhookVerifier).VerifyWebhook(t.Context(), req); err == nil {
			t.Fatal("tamper")
		}
	}
	if fmt.Sprint(types) != "[payment_intent.payment_failed payment_intent.succeeded checkout.session.completed refund.created charge.refunded customer.subscription.created invoice.paid customer.subscription.updated invoice.payment_failed customer.subscription.updated invoice.paid customer.subscription.updated customer.subscription.deleted]" {
		t.Fatal(types)
	}
}

func TestChargeBalanceSourceAndPartialRefund(t *testing.T) {
	b := business{t: t, pair: "payment/stripe"}
	type row struct {
		ID, Source, Type, Currency string
		Amount, Net, Fee           int
	}
	read := func(req string) []row {
		var page struct{ Data []row }
		if err := json.Unmarshal([]byte(b.run("list_balance_transactions", req, true)), &page); err != nil {
			t.Fatal(err)
		}
		return page.Data
	}
	var pi struct {
		ID     string
		Latest string `json:"latest_charge"`
	}
	if err := json.Unmarshal([]byte(b.run("create_payment_intent", `{"amount":32675,"currency":"usd"}`, true)), &pi); err != nil || pi.ID == "" {
		t.Fatal(err)
	}
	if len(read("{}")) != 0 {
		t.Fatal("unpaid intent posted")
	}
	b.change("succeed", pi.ID, true)
	b.change("succeed", pi.ID, false)
	ref := fmt.Sprintf(`{"payment_intent":%q}`, pi.ID)
	if err := json.Unmarshal([]byte(b.run("retrieve_payment_intent", ref, true)), &pi); err != nil || !strings.HasPrefix(pi.Latest, "ch_") {
		t.Fatal(err, pi)
	}
	if len(read(fmt.Sprintf(`{"source":%q}`, pi.ID))) != 0 {
		t.Fatal("intent exposed as charge")
	}
	paid := read(fmt.Sprintf(`{"source":%q,"type":"charge"}`, pi.Latest))
	if len(paid) != 1 || paid[0].Source != pi.Latest || paid[0].Amount != 32675 || paid[0].Currency != "usd" || paid[0].Net != paid[0].Amount-paid[0].Fee {
		t.Fatal(paid)
	}
	var refund struct{ ID, Charge string }
	if err := json.Unmarshal([]byte(b.run("create_refund", fmt.Sprintf(`{"payment_intent":%q,"amount":125}`, pi.ID), true)), &refund); err != nil || refund.Charge != pi.Latest {
		t.Fatal(err, refund)
	}
	b.run("create_refund", fmt.Sprintf(`{"payment_intent":%q,"amount":32675}`, pi.ID), false)
	all := read("{}")
	if len(all) != 2 || all[0].Net+all[1].Net != 32550 {
		t.Fatal(all)
	}
	first := read(`{"limit":1}`)
	rest := read(fmt.Sprintf(`{"starting_after":%q}`, first[0].ID))
	if len(rest) != 1 || first[0].ID == rest[0].ID {
		t.Fatal(first, rest)
	}
	b.run("list_balance_transactions", `{"starting_after":"missing"}`, false)
}

func TestBalanceReadNeverSilentlyDropsFilter(t *testing.T) {
	b := business{t: t, pair: "payment/stripe"}
	const op = "list_balance_transactions"
	empty := b.run(op, "{}", true)
	for _, raw := range []string{`{"source":null}`, `{"source":" "}`, `{"source":123}`, `{"charge":"ch_wrong_key"}`, `{"starting_after":"a","ending_before":"b"}`, `{"limit":0}`, `{"limit":1.25}`, `{"limit":101}`, `{"payout":"po_not_supported"}`} {
		b.run(op, raw, false)
	}
	if got := b.run(op, `{"limit":100}`, true); got != empty {
		t.Fatal(got)
	}
}
