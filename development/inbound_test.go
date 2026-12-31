package development_test

import (
	dev "github.com/domainry/domainry-connectors/development"
	"regexp"
	"strings"
	"testing"
)

func TestIncoming(t *testing.T) {
	cases := map[string]string{
		"google_workspace/google": "gmail.notification", "collaboration/teams": "created", "collaboration/microsoft_365": "created",
		"lead_source/tally": "form_response", "website_form/tally": "form_response", "customer_feedback/typeform": "form_response",
		"collaboration/slack": "message", "collaboration/discord": "interaction", "collaboration/feishu": "im.message.receive_v1", "feishu_collaboration/feishu": "im.message.receive_v1",
		"feishu_mail/feishu": "feishu_mail.message.notification", "appointment_scheduling/feishu_calendar": "feishu.calendar.event.created",
		"ecommerce/shopify": "orders.create", "logistics/shopify_fulfillment": "fulfillments.create",
		"delivery_operations/linear": "issue.create", "accounting/quickbooks": "data_change.invoice.create", "support/zendesk": "ticket.created",
		"social_message/facebook_messenger": "message", "whatsapp/meta_cloud_api": "message", "telephony/twilio": "message.status.delivered",
		"event_webinar/zoom_webinar": "webinar.started", "appointment_scheduling/cal_com": "booking_created", "appointment_scheduling/calendly": "invitee.created", "appointment_scheduling/google_calendar": "calendar_events.exists",
		"kyc_risk/persona": "inquiry.approved", "esign/docusign": "envelope-completed",
	}
	for pair, kind := range cases {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			a, err := dev.Bind(constructors[pair])(&b.m)
			if err != nil {
				t.Fatal(err)
			}
			switch pair {
			case "kyc_risk/persona":
				b.run("create_inquiry", `{"inquiry_template_id":"test"}`, true)
				b.change("succeed", b.flowID("inquiry"), true)
			case "esign/docusign":
				b.run("create_envelope", `{"input":{"status":"sent"}}`, true)
				b.change("succeed", b.flowID("envelope"), true)
			default:
				if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{"reference":"123","text":"order-23","answers":[{"type":"text","text":"order-23"}]}}`)); err != nil {
					t.Fatal(err)
				}
			}
			verifyEvent(t, &b, kind)
		})
	}
}

func TestWebsiteFormTallyFixtureCarriesSubmissionID(t *testing.T) {
	b := business{t: t, pair: "website_form/tally"}
	a, err := dev.Bind(constructors["website_form/tally"])(&b.m)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{"reference":"form-1"}}`)); err != nil {
		t.Fatal(err)
	}
	state := string(b.m.data)
	if !strings.Contains(state, `"submissionId":"form-1"`) || !strings.Contains(state, `"responseId":"form-1"`) {
		t.Fatalf("fixture state does not link the response to the selected target: %s", b.m.data)
	}
}

func TestTallyFixturesProjectBusinessData(t *testing.T) {
	for _, pair := range []string{"lead_source/tally", "website_form/tally"} {
		t.Run(pair, func(t *testing.T) {
			b := business{t: t, pair: pair}
			a, err := dev.BindProject(constructors[pair], "", academy)(&b.m)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{"reference":"course-42"}}`)); err != nil {
				t.Fatal(err)
			}
			state := string(b.m.data)
			for _, want := range []string{`"responseId":"course-42"`, `"formId":"course-42"`, `"value":"Robotics 1"`} {
				if !strings.Contains(state, want) {
					t.Fatalf("project data was not propagated to %s fixture, missing %s: %s", pair, want, state)
				}
			}
			if pair == "website_form/tally" && !strings.Contains(state, `"submissionId":"course-42"`) {
				t.Fatalf("website form fixture lost submission identity: %s", state)
			}
		})
	}
}

func TestTallyNewSubmissionsKeepFormAndHaveDistinctIDs(t *testing.T) {
	for _, pair := range []string{"lead_source/tally", "website_form/tally"} {
		b := business{t: t, pair: pair}
		a, err := dev.BindProject(constructors[pair], "", academy)(&b.m)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err = a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{}}`)); err != nil {
				t.Fatal(err)
			}
		}
		state := string(b.m.data)
		if !strings.Contains(state, "Robotics 1") || !strings.Contains(state, "Robotics 2") {
			t.Fatal(state)
		}
		ids := regexp.MustCompile(`"responseId":"([^"]+)"`).FindAllStringSubmatch(state, -1)
		forms := regexp.MustCompile(`"formId":"([^"]+)"`).FindAllStringSubmatch(state, -1)
		if len(ids) != 2 || len(forms) != 2 || ids[0][1] == ids[1][1] || forms[0][1] != forms[1][1] {
			t.Fatal(pair, ids, forms)
		}
		if pair == "website_form/tally" {
			for _, id := range ids {
				if !strings.Contains(state, `"submissionId":"`+id[1]+`"`) {
					t.Fatal("missing submission")
				}
			}
		}
	}
}

func TestTallyAuthorizedActionFields(t *testing.T) {
	const form = `{"demo":{"project":{"key":"classes","objects":[{"key":"booking","name":"Field visit","fields":{"title":"text","seats":"integer","confirmed":"boolean"}}],"form_keys":{"title":"question_A","seats":"question_B","confirmed":"question_C"}}}}`
	for _, pair := range []string{"lead_source/tally", "website_form/tally"} {
		t.Run(pair, func(t *testing.T) {
			m := new(memory)
			a, err := dev.BindProject(constructors[pair], "", form)(m)
			if err != nil {
				t.Fatal(err)
			}
			send := func(input string, ok bool) {
				t.Helper()
				before := string(m.data)
				err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":`+input+"}"))
				if (err == nil) != ok || !ok && before != string(m.data) {
					t.Fatal(input, err)
				}
			}
			send("{}", true)
			const linked = `{"reference":"123","text":"Birds","answers":[{"key":"seats","value":5},{"key":"confirmed","type":"INPUT_NUMBER","value":false},{"key":"title","value":"Birds"}]}`
			send(linked, true)
			for _, s := range []string{`"key":"question_A"`, `"key":"question_B"`, `"key":"question_C"`, `"value":5`, `"type":"CHECKBOXES"`, `"value":false`, `"value":"Birds"`, `"responseId":"123"`} {
				if !strings.Contains(string(m.data), s) {
					t.Fatal(s, string(m.data))
				}
			}
			send(`{"reference":"123"}`, false)
			send(strings.Replace(linked, "seats", "unknown", 1), false)
			send(strings.Replace(linked, "seats", "title", 1), false)
			send(strings.Replace(linked, ":5", ":5.2", 1), false)
			send(strings.Replace(linked, "false", "1", 1), false)
		})
	}
}

func TestIncomingResourceBeforeNotification(t *testing.T) {
	for _, tc := range []struct{ pair, op, payload, kind string }{
		{"appointment_scheduling/google_calendar", "list_scheduled_events", "{}", "calendar_events.exists"},
		{"appointment_scheduling/feishu_calendar", "calendar_event", `{"calendar_id":"primary","event_id":"123","time_zone":"UTC"}`, "feishu.calendar.event.created"},
		{"appointment_scheduling/cal_com", "list_scheduled_events", "{}", "booking_created"},
		{"appointment_scheduling/calendly", "list_scheduled_events", "{}", "invitee.created"},
		{"feishu_mail/feishu", "mail_read", `{"message_id":"123"}`, "feishu_mail.message.notification"},
		{"support/zendesk", "get_ticket", `{"ticket_id":"123"}`, "ticket.created"},
		{"delivery_operations/linear", "list_delivery_items", "{}", "issue.create"},
	} {
		t.Run(tc.pair, func(t *testing.T) {
			b := business{t: t, pair: tc.pair}
			a, err := dev.Bind(constructors[tc.pair])(&b.m)
			if err != nil {
				t.Fatal(err)
			}
			receive := func(title string) {
				if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{"reference":"123","text":"`+title+`"}}`)); err != nil {
					t.Fatal(err)
				}
			}
			receive("First appointment")
			first := b.run(tc.op, tc.payload, true)
			if !strings.Contains(first, "First appointment") || !strings.Contains(first, "123") {
				t.Fatal(first)
			}
			verifyEvent(t, &b, tc.kind)
			receive("stale")
			if next := b.run(tc.op, tc.payload, true); next != first || strings.Contains(string(b.m.data), "stale") {
				t.Fatal(next)
			}
		})
	}
}

func TestIncomingBrowserTicket(t *testing.T) {
	b := business{t: t, pair: "support/zendesk"}
	a, err := dev.Bind(constructors[b.pair])(&b.m)
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"first", "stale"} {
		if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{"reference":"4c502043-24de-4595-ab75-42cf36a59b95","text":"`+title+`"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	out := b.run("list_tickets", "{}", true)
	if !strings.Contains(out, `"count":1`) || !strings.Contains(out, `"subject":"first"`) || !strings.Contains(out, `"status":"new"`) || strings.Contains(out, "4c502043") {
		t.Fatal(out)
	}
}
