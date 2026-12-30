package development_test

import (
	"encoding/json"
	"fmt"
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
