package development_test

import (
	"encoding/json"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
	"time"
)

func verifyEvent(t *testing.T, b *business, kind string) sdk.VerifiedWebhook {
	t.Helper()
	a, err := dev.Bind(constructors[b.pair])(&b.m)
	if err != nil {
		t.Fatal(err)
	}
	var state struct{ Events []struct{ ID, Type string } }
	if json.Unmarshal(b.m.data, &state) != nil || len(state.Events) != 1 || state.Events[0].Type != kind {
		t.Fatal(state)
	}
	signer := a.(controller)
	now := time.Now()
	body, headers, err := signer.SignScenarioEvent(t.Context(), b.m.data, state.Events[0].ID, now)
	if err != nil {
		t.Fatal(err)
	}
	d := a.Descriptor()
	c := sdk.Connection{TenantID: "t", Key: "demo", ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}
	r := sdk.VerifyWebhookRequest{ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Connection: c, Body: body, Headers: headers, ReceivedAt: now}
	v := a.(sdk.WebhookVerifier)
	out, err := v.VerifyWebhook(t.Context(), r)
	if err != nil || out.EventType != kind || out.ExternalID == "" {
		t.Fatal(err, out.EventType)
	}
	switch b.pair {
	case "appointment_scheduling/google_calendar":
		r.Headers["X-Goog-Channel-Token"] = []string{"wrong"}
	case "google_workspace/google":
		r.Headers["Authorization"] = []string{"Bearer invalid"}
	default:
		r.Body = append(r.Body, 'x')
	}
	if _, err := v.VerifyWebhook(t.Context(), r); err == nil {
		t.Fatal("invalid payload accepted")
	}
	return out
}
func TestWalletEvents(t *testing.T) {
	for _, pair := range []string{"payment/wechat_pay", "payment/alipay"} {
		b := business{t: t, pair: pair}
		kind := "TRADE_SUCCESS"
		if pair == "payment/alipay" {
			b.run("create_native_payment_order", `{"merchant_order_no":"O1","subject":"Demo","amount_minor":100}`, true)
		} else {
			kind = "TRANSACTION.SUCCESS"
			out := b.run("create_jsapi_payment_order", `{"merchant_order_no":"O1","subject":"Demo","amount_minor":100,"payer_openid":"local"}`, true)
			if !strings.Contains(out, "pay_sign") || strings.Contains(string(b.m.data), "PRIVATE KEY") {
				t.Fatal("invalid local prepay")
			}
		}
		b.change("succeed", "O1", true)
		verifyEvent(t, &b, kind)
	}
}
