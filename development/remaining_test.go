package development_test

import (
	"encoding/json"
	"fmt"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

func (b *business) seed(input string) {
	b.t.Helper()
	a, e := dev.Bind(constructors[b.pair])(&b.m)
	if e != nil {
		b.t.Fatal(e)
	}
	if e = a.(changer).ChangeScenario(b.t.Context(), "demo", []byte(input)); e != nil {
		b.t.Fatal(e)
	}
}
func TestSupplementaryJourneys(t *testing.T) {
	for _, pair := range []string{"microsoft_365/microsoft", "google_workspace/google"} {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			b.run("calendar_list", "{}", true)
			out := b.run("calendar_event_create", `{"calendar_id":"primary","notifications":"notify_attendees","event":{"title":"Visit","start":{"date_time":"2026-04-12T09:00:00Z","time_zone":"UTC"},"end":{"date_time":"2026-04-12T10:00:00Z","time_zone":"UTC"},"attendees":[]}}`, true)
			var rec struct {
				ID      string `json:"event_id"`
				Version string
			}
			if json.Unmarshal([]byte(out), &rec) != nil || rec.ID == "" {
				t.Fatal(out)
			}
			for _, op := range []string{"calendar_event", "calendar_event_inspect"} {
				b.run(op, fmt.Sprintf(`{"calendar_id":"primary","time_zone":"UTC","event_id":%q}`, rec.ID), true)
			}
			update := fmt.Sprintf(`{"calendar_id":"primary","event_id":%q,"scope":"event","changes":{"title":"New visit"},"expected_version":%q,"notifications":"notify_attendees"}`, rec.ID, rec.Version)
			b.run("calendar_event_update", update, true)
			b.run("calendar_event_update", update, false)
		})
	}
	t.Run("smtp", func(t *testing.T) {
		b := business{t: t, pair: "email/smtp"}
		msg := `{"to":["local@example.invalid"],"subject":"protected","text":"otp-999999"}`
		b.run("send_security_email", msg, true)
		b.run("send_file_email", `{"to":["local@example.invalid"],"subject":"protected","text":"demo","_runtime_attachment_base64":"SGVsbG8=","_runtime_attachment_filename":"demo.txt","_runtime_attachment_content_type":"text/plain"}`, true)
		if strings.Contains(string(b.m.data), "999999") || strings.Contains(string(b.m.data), "protected") || strings.Contains(string(b.m.data), "SGVsbG8") {
			t.Fatal("sensitive data retained")
		}
	})
	t.Run("stripe", func(t *testing.T) {
		b := business{t: t, pair: "payment/stripe"}
		create := func(op, body string) string {
			out := b.run(op, body, true)
			var rec struct{ ID string }
			if json.Unmarshal([]byte(out), &rec) != nil || rec.ID == "" {
				t.Fatal(out)
			}
			return rec.ID
		}
		b.seed(`{"action":"price","id":"price_a","currency":"usd","amount":1000}`)
		b.seed(`{"action":"price","id":"price_b","currency":"usd","amount":1000,"recurring":true}`)
		session := create("create_checkout_session", `{"price":"price_a","mode":"payment"}`)
		b.run("expire_checkout_session", fmt.Sprintf(`{"session":%q}`, session), true)
		for _, op := range []string{"confirm_payment_intent", "cancel_payment_intent"} {
			pi := create("create_payment_intent", `{"amount":1000,"currency":"usd"}`)
			b.run(op, fmt.Sprintf(`{"payment_intent":%q}`, pi), true)
		}
		b.run("list_refunds", "{}", true)
		customer := create("create_customer", `{"name":"test"}`)
		sub := create("create_subscription", fmt.Sprintf(`{"customer":%q,"price":"price_b"}`, customer))
		b.run("update_subscription", fmt.Sprintf(`{"subscription":%q,"cancel_at_period_end":true}`, sub), true)
	})
	t.Run("bookings", func(t *testing.T) {
		for _, pair := range []string{"appointment_scheduling/feishu_calendar", "appointment_scheduling/google_calendar"} {
			b := business{t: t, pair: pair}
			b.run("enqueue_booking", `{"start":"2026-06-01T09:00:00Z","end":"2026-06-01T10:00:00Z","attendees":[{"email":"guest@example.invalid"}],"metadata":{"order":"1"},"summary":"Test"}`, true)
			if strings.Contains(pair, "feishu") {
				b.run("calendar_list", "{}", true)
			} else {
				b.run("watch_scheduled_events", `{"channel_id":"local","address":"https://example.invalid/events"}`, true)
			}
		}
		b := business{t: t, pair: "appointment_scheduling/calendly"}
		b.run("create_scheduling_link", `{"owner":"https://example.invalid/demo","owner_type":"EventType"}`, true)
		b.seed(`{"action":"booking","booking":{"id":"visit","start":"2026-06-01T09:00:00Z","end":"2026-06-01T10:00:00Z"}}`)
		b.run("list_scheduled_events", `{"user":"demo"}`, true)
		b.run("cancel_scheduled_event", `{"event_uuid":"visit"}`, true)
	})
	t.Run("others", func(t *testing.T) {
		b := business{t: t, pair: "accounting/quickbooks"}
		b.run("create_journal_entry", `{"batch_key":"b","entry_key":"e","currency":"JPY","transaction_date":"2026-01-01","lines":[{"side":"debit","amount":1,"account_id":"101","tax_code":"2"},{"side":"credit","amount":1,"account_id":"102","tax_code":"2"}]}`, true)
		b.run("list_payments", "{}", true)
		b.run("list_invoices", "{}", true)
		b = business{t: t, pair: "payment/wechat_pay"}
		b.run("create_native_payment_order", `{"subject":"demo","merchant_order_no":"ord","amount_minor":100}`, true)
		b.run("close_payment_order_now", `{"merchant_order_no":"ord"}`, true)
		b = business{t: t, pair: "esign/docusign"}
		b.run("list_envelope_status_changes", `{"from_date":"2026-01-01T00:00:00Z"}`, true)
		b = business{t: t, pair: "esign/adobe_sign"}
		b.run("list_envelope_status_changes", "{}", true)
		b = business{t: t, pair: "logistics/sf_express"}
		b.run("create_shipment_operation", `{"input":{"orderId":"ord"}}`, true)
		b = business{t: t, pair: "logistics/dhl"}
		b.run("create_pickup", `{"input":{"orderId":"ord"}}`, true)
		b.run("update_pickup", fmt.Sprintf(`{"pickup_id":%q,"input":{"orderId":"ord2"}}`, b.flowID("pickup")), true)
	})
}

func TestGraphNamedZonesShareOneInstantTimeline(t *testing.T) {
	b := business{t: t, pair: "microsoft_365/microsoft"}
	create := func(zone, start, end string, ok bool) {
		b.run("calendar_event_create", fmt.Sprintf(`{"calendar_id":"primary","notifications":"notify_attendees","event":{"title":"Design review","start":{"date_time":%q,"time_zone":%q},"end":{"date_time":%q,"time_zone":%q},"attendees":[]}}`, start, zone, end, zone), ok)
	}
	create("Asia/Shanghai", "2026-04-12T09:30:00+08:00", "2026-04-12T10:45:00+08:00", true)
	create("UTC", "2026-04-12T01:31:00Z", "2026-04-12T02:00:00Z", false)
	create("Asia/Shanghai", "2026-04-12T09:30:00Z", "2026-04-12T10:45:00Z", false)
	create("America/New_York", "2026-11-01T01:30:00-04:00", "2026-11-01T01:30:00-05:00", true)
	for _, stamp := range []string{"2026-04-12T01:30:00", "2026-04-12T02:45:00", "2026-11-01T05:30:00", "2026-11-01T06:30:00"} {
		if !strings.Contains(string(b.m.data), stamp) {
			t.Fatalf("missing UTC boundary %s", stamp)
		}
	}
}
