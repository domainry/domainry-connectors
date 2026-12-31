package development_test

import (
	"encoding/json"
	"fmt"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

func TestAuthorizedResourceChoices(t *testing.T) {
	choice := func(b *business, op, field string) string {
		t.Helper()
		a, err := dev.Bind(constructors[b.pair])(&b.m)
		if err != nil {
			t.Fatal(err)
		}
		preview := a.(interface {
			PreviewGranted([]byte, map[string]string) ([]byte, error)
		})
		raw, err := preview.PreviewGranted(b.m.data, map[string]string{})
		if err != nil || strings.Contains(string(raw), "target_choices") {
			t.Fatal("ungranted", err)
		}
		raw, err = preview.PreviewGranted(b.m.data, map[string]string{"op/" + op: "allowed"})
		var data struct {
			Operations []struct {
				Operation string
				Choices   map[string][]struct{ Value, Label string } `json:"target_choices"`
			}
		}
		if err != nil || json.Unmarshal(raw, &data) != nil || len(data.Operations) != 1 || data.Operations[0].Operation != op {
			t.Fatal(b.pair, err)
		}
		items := data.Operations[0].Choices[field]
		if len(items) == 0 || items[0].Label == "" || items[0].Value == "" {
			t.Fatal(field)
		}
		return items[0].Value
	}
	b := business{t: t, pair: "esign/signnow"}
	id := choice(&b, "send_envelope", "envelope_id")
	b.run("send_envelope", fmt.Sprintf(`{"envelope_id":%q,"input":{"returnUrl":"https://app.invalid"}}`, id), true)
	if choice(&b, "send_envelope", "envelope_id") == id {
		t.Fatal("reused document")
	}
	b = business{t: t, pair: "kyc_risk/persona"}
	template := choice(&b, "create_inquiry", "inquiry_template_id")
	b.run("create_inquiry", fmt.Sprintf(`{"inquiry_template_id":%q,"reference-id":"customer-B"}`, template), true)
	if !strings.Contains(b.run("get_inquiry", fmt.Sprintf(`{"inquiry_id":%q}`, b.flowID("inquiry")), true), "customer-B") {
		t.Fatal("lost customer")
	}
	b = business{t: t, pair: "appointment_scheduling/microsoft_booking"}
	svc := choice(&b, "create_booking", "service_id")
	b.run("create_booking", fmt.Sprintf(`{"start":"2026-08-01T09:00:00Z","end":"2026-08-01T10:00:00Z","serviceId":%q,"serviceName":"古籍修复"}`, svc), true)
	var list struct {
		Value []struct{ ID, ServiceID, ServiceName string }
	}
	check := func() {
		if json.Unmarshal([]byte(b.run("list_scheduled_events", "{}", true)), &list) != nil || len(list.Value) != 1 || list.Value[0].ServiceID != svc || list.Value[0].ServiceName != "古籍修复" {
			t.Fatal(list)
		}
	}
	check()
	b.run("reschedule_scheduled_event", fmt.Sprintf(`{"booking_uid":%q,"start":"2026-08-02T09:00:00Z","end":"2026-08-02T10:00:00Z"}`, list.Value[0].ID), true)
	list.Value = nil
	check()
}
