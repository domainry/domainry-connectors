package development_test

import (
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

func (b *business) flowID(kind string) string {
	b.t.Helper()
	var state struct {
		Flows map[string]struct{ Object string }
	}
	if json.Unmarshal(b.m.data, &state) != nil {
		b.t.Fatal("no flows")
	}
	for k, f := range state.Flows {
		if f.Object == kind {
			return k
		}
	}
	b.t.Fatal(kind)
	return ""
}
func TestLifecycle(t *testing.T) {
	for _, pair := range []string{"payment/wechat_pay", "payment/alipay"} {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			create := `{"merchant_order_no":"ORD-1","subject":"meal","amount_minor":1990}`
			query := `{"merchant_order_no":"ORD-1"}`
			refund := `{"merchant_order_no":"ORD-1","merchant_refund_no":"R1","refund_amount_minor":1200,"total_amount_minor":1990}`
			b.run("create_native_payment_order", create, true)
			b.run("create_payment_refund", refund, false)
			b.change("succeed", "ORD-1", true)
			b.change("succeed", "ORD-1", false)
			if out := b.run("query_payment_order", query, true); !strings.Contains(out, "1990") || !strings.Contains(out, "success") {
				t.Fatal(out)
			}
			b.run("close_payment_order", query, false)
			b.run("create_payment_refund", refund, true)
			b.run("create_payment_refund", strings.Replace(refund, "R1", "R2", 1), false)
			lookup := `{"merchant_order_no":"ORD-1","merchant_refund_no":"R1"}`
			if pair == "payment/wechat_pay" {
				lookup = `{"merchant_refund_no":"R1"}`
			}
			b.run("query_payment_refund", lookup, true)
			b.run("create_native_payment_order", strings.Replace(create, "ORD-1", "ORD-2", 1), true)
			b.run("close_payment_order", strings.Replace(query, "ORD-1", "ORD-2", 1), true)
			b.change("succeed", "ORD-2", false)
		})
	}
	for _, provider := range []string{"adobe_sign", "docusign", "signnow", "fadada"} {
		t.Run(provider, func(t *testing.T) {
			for _, cancel := range []bool{false, true} {
				b := business{t: t, pair: "esign/" + provider}
				id := "document-1"
				if provider != "signnow" {
					b.run("create_envelope", `{"input":{"emailSubject":"agreement"}}`, true)
					id = b.flowID("envelope")
				}
				req := fmt.Sprintf(`{"envelope_id":%q,"input":{"returnUrl":"https://app.invalid"}}`, id)
				if provider == "adobe_sign" {
					req = fmt.Sprintf(`{"envelope_id":%q}`, id)
				}
				b.run("create_recipient_view", req, false)
				send := req
				if provider != "signnow" {
					send = fmt.Sprintf(`{"envelope_id":%q}`, id)
				}
				b.run("send_envelope", send, true)
				b.run("create_recipient_view", req, true)
				if cancel {
					b.run("void_envelope", fmt.Sprintf(`{"envelope_id":%q,"reason":"cancel"}`, id), true)
				} else {
					b.change("succeed", id, true)
				}
				b.run("send_envelope", send, false)
				b.run("get_envelope", fmt.Sprintf(`{"envelope_id":%q}`, id), true)
			}
		})
	}
	for _, provider := range []string{"fedex", "dhl", "sf_express", "ups"} {
		t.Run(provider, func(t *testing.T) {
			b := business{t: t, pair: "logistics/" + provider}
			b.run("create_shipment", `{"input":{"orderId":"order-7"}}`, true)
			id := b.flowID("shipment")
			b.change("fail", id, true)
			b.change("succeed", id, true)
			b.change("succeed", id, true)
			b.change("fail", id, false)
			if out := b.run("track_shipment", fmt.Sprintf(`{"tracking_number":%q}`, id), true); !strings.Contains(out, "delivered") {
				t.Fatal(out)
			}
			if provider == "dhl" || provider == "fedex" {
				b.run("create_pickup", `{"input":{"orderId":"order-7"}}`, true)
				id := b.flowID("pickup")
				cancel := fmt.Sprintf(`{"pickup_id":%q,"requestorName":"example"}`, id)
				if provider == "fedex" {
					cancel = fmt.Sprintf(`{"pickup_id":%q}`, id)
				}
				b.run("cancel_pickup", cancel, true)
				b.run("cancel_pickup", fmt.Sprintf(`{"pickup_id":%q}`, id), false)
			}
		})
	}
	b := business{t: t, pair: "kyc_risk/persona"}
	b.run("create_inquiry", `{"inquiry_template_id":"template","reference-id":"order-9"}`, true)
	id := b.flowID("inquiry")
	b.change("fail", id, true)
	b.change("succeed", id, false)
	if out := b.run("get_inquiry", fmt.Sprintf(`{"inquiry_id":%q}`, id), true); !strings.Contains(out, "declined") || !strings.Contains(out, "order-9") {
		t.Fatal(out)
	}
	b = business{t: t, pair: "logistics/shopify_fulfillment"}
	b.run("create_fulfillment", `{"input":{"trackingInfo":{"number":"N1"}}}`, true)
	id = b.flowID("fulfillment")
	update := fmt.Sprintf(`{"fulfillment_id":%q,"input":{"number":"N2"}}`, id)
	b.run("update_fulfillment_tracking", update, true)
	b.run("cancel_fulfillment", fmt.Sprintf(`{"fulfillment_id":%q}`, id), true)
	b.run("update_fulfillment_tracking", update, false)
}

func TestWalletExpiryAndLateCallbacks(t *testing.T) {
	for _, pair := range []string{"payment/alipay", "payment/wechat_pay"} {
		t.Run(pair, func(t *testing.T) {
			b := business{pair: pair, t: t}
			const order = `{"merchant_order_no":"A","subject":"deposit","amount_minor":1990,"expires_at":"2026-01-01T08:01:00+08:00"}`
			b.run("create_native_payment_order", strings.Replace(order, "08:01", "08:00", 1), false)
			b.run("create_native_payment_order", order, true)
			b.run("create_native_payment_order", strings.Replace(order, `"A"`, `"B"`, 1), true)
			b.seed(`{"action":"advance","seconds":59}`)
			b.change("succeed", "A", true)
			b.seed(`{"action":"advance","seconds":1}`)
			b.change("succeed", "B", false)
			if !strings.Contains(b.run("query_payment_order", `{"merchant_order_no":"B"}`, true), "closed") {
				t.Fatal("expiry lost")
			}
			if !strings.Contains(b.run("query_payment_order", `{"merchant_order_no":"A"}`, true), "success") {
				t.Fatal("settled order expired")
			}
			const refund = `{"merchant_order_no":"A","merchant_refund_no":"R1","refund_amount_minor":1000,"total_amount_minor":1990}`
			b.run("create_payment_refund", refund, true)
			b.run("create_payment_refund", refund, false)
			b.run("create_payment_refund", strings.NewReplacer("R1", "R2", "1000", "991").Replace(refund), false)
			b.run("create_payment_refund", strings.NewReplacer("R1", "R2", "1000", "990").Replace(refund), true)
			b.run("create_payment_refund", strings.NewReplacer("R1", "R3", "1000", "1").Replace(refund), false)
			var state struct{ Events []struct{ ID string } }
			if json.Unmarshal(b.m.data, &state) != nil || len(state.Events) != 1 {
				t.Fatal("duplicate or missing successful payment event")
			}
		})
	}
}

func TestOwnedTransitions(t *testing.T) {
	for _, pair := range []string{"esign/docusign", "esign/adobe_sign", "esign/fadada", "esign/signnow", "kyc_risk/persona", "app_review/google_play_console"} {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			a, e := dev.BindProject(constructors[pair], "", academy)(&b.m)
			if e != nil {
				t.Fatal(e)
			}
			call := func(record, op, payload string, ok bool) string {
				t.Helper()
				ctx, e := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Object: "course", Record: record, Action: "course.approve", Fields: map[string]any{"title": record}})
				if e != nil {
					t.Fatal(e)
				}
				for _, o := range a.Descriptor().Operations {
					if o.Key != op {
						continue
					}
					c := sdk.Connection{Key: "demo", TenantID: "t", ConnectorKey: o.ConnectorKey, ProviderKey: o.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}
					before := string(b.m.data)
					out, e := a.Call(ctx, sdk.CallRequest{Connection: c, Principal: sdk.Principal{TenantID: "t"}, ConnectorKey: o.ConnectorKey, ProviderKey: o.ProviderKey, OperationKey: op, ContractSHA256: o.ContractSHA256, Mode: o.Mode, RequestRef: record + "-" + op, Payload: []byte(payload)})
					if (e == nil) != ok || (!ok && before != string(b.m.data)) {
						t.Fatal(op, record, e, string(out.Payload))
					}
					return string(out.Payload)
				}
				t.Fatal(op)
				return ""
			}
			switch pair {
			case "app_review/google_play_console":
				var v struct{ Reviews []struct{ ReviewID string } }
				if json.Unmarshal([]byte(call("north", "list_reviews", "{}", true)), &v) != nil || len(v.Reviews) != 1 || v.Reviews[0].ReviewID == "" {
					t.Fatal(v)
				}
				reply := fmt.Sprintf(`{"review_id":%q,"reply_text":"appreciated"}`, v.Reviews[0].ReviewID)
				call("south", "list_reviews", "{}", true)
				call("south", "reply_review", reply, false)
				call("north", "reply_review", reply, true)
				if strings.Contains(call("south", "list_reviews", "{}", true), "appreciated") || !strings.Contains(call("north", "list_reviews", "{}", true), "appreciated") {
					t.Fatal("crossed reviews")
				}
			case "kyc_risk/persona":
				call("north", "create_inquiry", `{"reference-id":"application"}`, true)
				id := b.flowID("inquiry")
				query := fmt.Sprintf(`{"inquiry_id":%q}`, id)
				call("south", "get_inquiry", query, false)
				b.change("succeed", id, true)
				b.change("fail", id, false)
				if !strings.Contains(call("north", "get_inquiry", query, true), "approved") {
					t.Fatal("wrong decision")
				}
			default:
				id := "contract"
				if pair != "esign/signnow" {
					call("north", "create_envelope", `{"input":{"emailSubject":"agreement"}}`, true)
					id = b.flowID("envelope")
				}
				query := fmt.Sprintf(`{"envelope_id":%q}`, id)
				send := query
				if pair == "esign/signnow" {
					send = fmt.Sprintf(`{"envelope_id":%q,"input":{"returnUrl":"https://app.invalid"}}`, id)
				}
				call("north", "send_envelope", send, true)
				call("south", "get_envelope", query, false)
				b.change("fail", id, true)
				b.change("succeed", id, false)
				out := call("north", "get_envelope", query, true)
				if !strings.Contains(out, "declined") && !strings.Contains(out, "CANCELLED") {
					t.Fatal(out)
				}
			}
		})
	}
}
