package development_test

import (
	"encoding/json"
	"fmt"
	cal "github.com/domainry/domainry-connectors/providers/appointment_scheduling/google_calendar"
	google "github.com/domainry/domainry-connectors/providers/google_workspace/google"
	"strings"
	"testing"
)

func TestBookingLifecycle(t *testing.T) {
	m := new(memory)
	req := `{"start":"2026-04-12T09:00:00Z","end":"2026-04-12T10:00:00Z","summary":"appointment"}`
	r, err := m.call(t, cal.New, "create_booking", req)
	if err != nil {
		t.Fatal(err)
	}
	var event struct{ ID string }
	if json.Unmarshal(r.Payload, &event) != nil || event.ID == "" {
		t.Fatal(string(r.Payload))
	}
	if _, err = m.call(t, cal.New, "create_booking", req); err == nil {
		t.Fatal("overbooking")
	}
	if _, err = m.call(t, cal.New, "reschedule_scheduled_event", fmt.Sprintf(`{"event_uuid":%q,"start":"2026-04-12T11:00:00Z","end":"2026-04-12T12:00:00Z"}`, event.ID)); err != nil {
		t.Fatal(err)
	}
	page, err := m.call(t, cal.New, "list_scheduled_events", "{}")
	if err != nil || !strings.Contains(string(page.Payload), "11:00:00Z") {
		t.Fatal(err, string(page.Payload))
	}
	if _, err = m.call(t, cal.New, "cancel_scheduled_event", fmt.Sprintf(`{"event_uuid":%q}`, event.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err = m.call(t, cal.New, "create_booking", req); err != nil {
		t.Fatal(err)
	}
}
func TestWorkspaceCalendar(t *testing.T) {
	m := new(memory)
	create := `{"calendar_id":"primary","notifications":"notify_attendees","event":{"title":"Visit","start":{"date_time":"2026-04-12T09:00:00Z","time_zone":"UTC"},"end":{"date_time":"2026-04-12T10:00:00Z","time_zone":"UTC"},"attendees":[]}}`
	if _, err := m.call(t, google.New, "calendar_event_create", create); err != nil {
		t.Fatal(err)
	}
	window := `"window":{"start":"2026-04-12T08:00:00Z","end":"2026-04-12T12:00:00Z"},"time_zone":"UTC"}`
	for op, payload := range map[string]string{"calendar_events": `{"calendar_id":"primary",` + window, "calendar_availability": `{"calendar_ids":["primary"],` + window} {
		r, err := m.call(t, google.New, op, payload)
		if err != nil || !strings.Contains(string(r.Payload), "09:00:00") {
			t.Fatal(op, err, string(r.Payload))
		}
	}
}
func TestNativeMailCalendar(t *testing.T) {
	b := business{t: t, pair: "google_workspace/google"}
	b.run("gmail_watch", `{"topic_name":"projects/demo/topics/local"}`, true)
	b.run("gmail_send_message", `{"to":["test@example.invalid"],"text":"hello","subject":"order","rfc_message_id":"<demo@example.invalid>"}`, true)
	b.run("gmail_stop", "{}", true)
	b.run("gmail_get_profile", "{}", true)
	var page struct{ Messages []struct{ ID string } }
	if json.Unmarshal([]byte(b.run("gmail_list_messages", "{}", true)), &page) != nil || len(page.Messages) != 1 {
		t.Fatal("missing message")
	}
	b.run("gmail_get_message", fmt.Sprintf(`{"message_id":%q}`, page.Messages[0].ID), true)
	b = business{t: t, pair: "microsoft_365/microsoft"}
	create := `{"calendar_id":"primary","notifications":"notify_attendees","event":{"title":"Visit","start":{"date_time":"2026-04-12T09:00:00Z","time_zone":"UTC"},"end":{"date_time":"2026-04-12T10:00:00Z","time_zone":"UTC"},"attendees":[]}}`
	out := b.run("calendar_event_create", create, true)
	b.run("calendar_event_create", create, false)
	var rec struct {
		ID      string `json:"event_id"`
		Version string
	}
	if json.Unmarshal([]byte(out), &rec) != nil || rec.ID == "" {
		t.Fatal(out)
	}
	b.run("calendar_event_inspect", fmt.Sprintf(`{"calendar_id":"primary","time_zone":"UTC","event_id":%q}`, rec.ID), true)
	patch := fmt.Sprintf(`{"calendar_id":"primary","event_id":%q,"scope":"event","changes":{"title":"Updated"},"expected_version":%q,"notifications":"notify_attendees"}`, rec.ID, rec.Version)
	b.run("calendar_event_update", patch, true)
	b.run("calendar_event_update", patch, false)
	window := `"window":{"start":"2026-04-12T08:00:00Z","end":"2026-04-12T12:00:00Z"},"time_zone":"UTC"}`
	for op, payload := range map[string]string{"calendar_events": `{"calendar_id":"primary",` + window, "calendar_availability": `{"calendar_ids":["primary"],` + window} {
		if result := b.run(op, payload, true); !strings.Contains(result, "09:00:00") {
			t.Fatal(result)
		}
	}
}

func TestBookingProviders(t *testing.T) {
	for _, pair := range []string{"appointment_scheduling/cal_com", "appointment_scheduling/microsoft_booking", "appointment_scheduling/feishu_calendar"} {
		b := business{t: t, pair: pair}
		create := `{"start":"2026-08-01T09:00:00Z","end":"2026-08-01T10:00:00Z","attendee":{"name":"Dev","timeZone":"UTC","email":"demo@example.invalid"},"eventTypeId":1}`
		switch pair {
		case "appointment_scheduling/cal_com":
			create = strings.Replace(create, `"end":"2026-08-01T10:00:00Z",`, `"lengthInMinutes":60,`, 1)
		case "appointment_scheduling/microsoft_booking":
			create = `{"start":"2026-08-01T09:00:00Z","end":"2026-08-01T10:00:00Z","customerName":"Dev","customerEmailAddress":"demo@example.invalid","serviceId":"one"}`
		default:
			create = `{"start":"2026-08-01T09:00:00Z","end":"2026-08-01T10:00:00Z","timeZone":"UTC","summary":"Review","attendee":{"email":"demo@example.invalid"}}`
		}
		b.run("create_booking", create, true)
		b.run("create_booking", create, false)
		var snapshot struct{ Slots map[string]any }
		if json.Unmarshal(b.m.data, &snapshot) != nil || len(snapshot.Slots) != 1 {
			t.Fatal(pair)
		}
		for id := range snapshot.Slots {
			if strings.HasSuffix(pair, "feishu_calendar") {
				b.run("calendar_event", fmt.Sprintf(`{"calendar_id":"primary","event_id":%q,"time_zone":"UTC"}`, id), true)
				b.run("calendar_events", `{"calendar_id":"primary","time_zone":"UTC","window":{"start":"2026-08-01T08:00:00Z","end":"2026-08-01T11:00:00Z"}}`, true)
				b.run("calendar_availability", `{"calendar_ids":["primary"],"time_zone":"UTC","window":{"start":"2026-08-01T08:00:00Z","end":"2026-08-01T11:00:00Z"}}`, true)
				continue
			}
			reschedule := fmt.Sprintf(`{"booking_uid":%q,"start":"2026-08-01T11:00:00Z","end":"2026-08-01T12:00:00Z"}`, id)
			if strings.HasSuffix(pair, "cal_com") {
				reschedule = strings.Replace(reschedule, `,"end":"2026-08-01T12:00:00Z"`, "", 1)
			}
			b.run("reschedule_scheduled_event", reschedule, true)
			if !strings.Contains(b.run("list_scheduled_events", "{}", true), id) {
				t.Fatal(pair)
			}
			b.run("cancel_scheduled_event", fmt.Sprintf(`{"event_uuid":%q}`, id), true)
		}
	}
}
