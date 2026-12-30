package development_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
