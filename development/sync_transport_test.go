package development_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	dev "github.com/domainry/domainry-connectors/development"
)

func TestNotificationToMailboxHistory(t *testing.T) {
	for _, subject := range []string{"Airport pickup", "归还投影仪"} {
		t.Run(subject, func(t *testing.T) {
			b := business{t: t, pair: "google_workspace/google"}
			var before, after struct{ HistoryID, EmailAddress string }
			if json.Unmarshal([]byte(b.run("gmail_get_profile", "{}", true)), &before) != nil || before.HistoryID == "" {
				t.Fatal(before)
			}
			a, err := dev.Bind(constructors[b.pair])(&b.m)
			if err != nil {
				t.Fatal(err)
			}
			if err = a.(changer).ChangeScenario(t.Context(), "demo", fmt.Appendf(nil, `{"action":"receive","inbound":{"reference":"dispatch","text":%q}}`, subject)); err != nil {
				t.Fatal(err)
			}
			event := verifyEvent(t, &b, "gmail.notification")
			var notification struct {
				Routes []struct{ Kind, Value string }
				Data   struct {
					History string `json:"history_id"`
				}
				Tasks []string `json:"wake_tasks"`
			}
			if json.Unmarshal(event.Payload, &notification) != nil || len(notification.Routes) != 1 || notification.Routes[0].Kind != "email" || notification.Routes[0].Value != before.EmailAddress || len(notification.Tasks) != 1 {
				t.Fatal(notification)
			}
			if json.Unmarshal([]byte(b.run("gmail_get_profile", "{}", true)), &after) != nil || after.HistoryID != notification.Data.History || after.HistoryID == before.HistoryID || after.EmailAddress != before.EmailAddress {
				t.Fatal(after)
			}
			read := func(id, label string) string {
				return b.run("sync_email_history", fmt.Sprintf(`{"start_history_id":%q,"label_id":%q}`, id, label), true)
			}
			raw := read(before.HistoryID, "INBOX")
			if read(before.HistoryID, "INBOX") != raw {
				t.Fatal("history replay changed")
			}
			var page struct {
				HistoryID string
				History   []struct {
					ID            string
					MessagesAdded []struct {
						Message struct {
							ID, ThreadID string
							LabelIDs     []string
						}
					}
				}
			}
			if json.Unmarshal([]byte(raw), &page) != nil || page.HistoryID != after.HistoryID || len(page.History) != 1 || page.History[0].ID != page.HistoryID || len(page.History[0].MessagesAdded) != 1 {
				t.Fatal(raw)
			}
			ref := page.History[0].MessagesAdded[0].Message
			if len(ref.LabelIDs) != 1 || ref.LabelIDs[0] != "INBOX" || ref.ID == "" {
				t.Fatal(ref)
			}
			var message struct {
				ID, ThreadID string
				Payload      struct{ Body struct{ Data string } }
			}
			get := fmt.Sprintf(`{"message_id":%q}`, ref.ID)
			if json.Unmarshal([]byte(b.run("gmail_get_message", get, true)), &message) != nil || message.ID != ref.ID || message.ThreadID != ref.ThreadID {
				t.Fatal(message)
			}
			text, e := base64.RawURLEncoding.DecodeString(message.Payload.Body.Data)
			if e != nil || string(text) != subject {
				t.Fatal(string(text), e)
			}
			for _, body := range []string{read(before.HistoryID, "SENT"), read(after.HistoryID, "INBOX")} {
				if !strings.Contains(body, `"history":[]`) {
					t.Fatal(body)
				}
			}
			b.run("sync_email_history", `{"start_history_id":"9999"}`, false)
			other := business{t: t, pair: b.pair}
			other.run("gmail_get_message", get, false)
		})
	}
}

func TestNativeSyncTransport(t *testing.T) {
	for _, tc := range []struct{ pair, op, field, input string }{
		{"google_workspace/google", "sync_calendar", "items", `{"calendar_id":"team@example.invalid"}`},
		{"google_workspace/google", "sync_drive_file_refs", "files", `{"query":"trashed = false"}`},
		{"microsoft_365/microsoft", "sync_calendar", "value", "{}"},
		{"microsoft_365/microsoft", "sync_contacts", "value", "{}"},
		{"microsoft_365/microsoft", "sync_onedrive_file_refs", "value", "{}"},
		{"microsoft_365/microsoft", "sync_outlook_mail", "value", "{}"},
	} {
		t.Run(tc.pair+"/"+tc.op, func(t *testing.T) {
			b := business{t: t, pair: tc.pair}
			raw := b.run(tc.op, tc.input, true)
			var result map[string]json.RawMessage
			if json.Unmarshal([]byte(raw), &result) != nil || string(result[tc.field]) != "[]" {
				t.Fatal(raw)
			}
			if b.run(tc.op, tc.input, true) != raw {
				t.Fatal("unstable replay")
			}
			b.run(tc.op, `{"limit":1001}`, false)
			if strings.HasPrefix(tc.pair, "google") {
				b.run(tc.op, `{"page_token":"foreign"}`, false)
			} else {
				b.run(tc.op, `{"skip_token":"foreign"}`, false)
			}
		})
	}
}

func TestGraphMailboxPages(t *testing.T) {
	b := business{t: t, pair: "microsoft_365/microsoft"}
	send := func(subject string) {
		b.run("mail_send", fmt.Sprintf(`{"message":{"subject":%q,"to":[{"address":"test@example.invalid"}],"cc":[],"bcc":[],"text":"Receipt"}}`, subject), true)
	}
	send("First")
	send("Second")
	var first struct {
		Value []struct{ Subject string }
		Next  string `json:"@odata.nextLink"`
	}
	raw := b.run("sync_outlook_mail", `{"limit":1}`, true)
	if json.Unmarshal([]byte(raw), &first) != nil || len(first.Value) != 1 || first.Value[0].Subject != "First" {
		t.Fatal(raw)
	}
	next, err := url.Parse(first.Next)
	if err != nil || next.Path != "/v1.0/me/messages" || next.Query().Get("$skiptoken") == "" {
		t.Fatal(first.Next)
	}
	query := fmt.Sprintf(`{"skip_token":%q,"limit":1}`, next.Query().Get("$skiptoken"))
	last := b.run("sync_outlook_mail", query, true)
	if !strings.Contains(last, `"subject":"Second"`) || strings.Contains(last, "@odata.nextLink") || b.run("sync_outlook_mail", query, true) != last {
		t.Fatal(last)
	}
	b.run("sync_contacts", query, false)
	send("Third")
	b.run("sync_outlook_mail", query, false)
}

func TestHistoryRevisionIsolationAndReset(t *testing.T) {
	mailbox := func() *business {
		b := &business{t: t, pair: "google_workspace/google"}
		b.change("reset", "", true)
		return b
	}
	history := func(b *business) string {
		var profile struct{ HistoryID string }
		if json.Unmarshal([]byte(b.run("gmail_get_profile", "{}", true)), &profile) != nil || profile.HistoryID == "" {
			t.Fatal(profile)
		}
		return fmt.Sprintf(`{"start_history_id":%q}`, profile.HistoryID)
	}
	a, b := mailbox(), mailbox()
	start := history(a)
	a.run("sync_email_history", start, true)
	b.run("sync_email_history", start, false)
	a.change("reset", "", true)
	a.run("sync_email_history", start, false)
	a.run("sync_email_history", history(a), true)
}
