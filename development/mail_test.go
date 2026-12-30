package development_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	dev "github.com/domainry/domainry-connectors/development"
	feishu "github.com/domainry/domainry-connectors/providers/feishu_mail/feishu"
	google "github.com/domainry/domainry-connectors/providers/google_workspace/google"
	ms "github.com/domainry/domainry-connectors/providers/microsoft_365/microsoft"
)

func TestMailbox(t *testing.T) {
	for k, build := range map[string]dev.Constructor{"gmail": google.New, "graph-kql": ms.New, "feishu-mail": feishu.New} {
		t.Run(k, func(t *testing.T) {
			m := new(memory)
			a, err := dev.Bind(build)(m)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.(interface {
				ChangeScenario(context.Context, string, []byte) error
			}).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive_mail","letter":{"message":{"summary":{"id":"original","thread_id":"ticket","from":[{"address":"test@example.invalid"}],"to":[],"cc":[],"reply_to":[],"subject":"Visit","is_draft":false,"metadata_complete":true},"body":{"text":"confirm","complete":true,"omitted_reasons":[]}},"attachments":{"demo":"YWJj"}}}`)); err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct{ op, body, expect string }{
				{"mail_read", `{"message_id":"original"}`, "confirm"},
				{"mail_attachment_download", `{"message_id":"original","attachment_id":"demo"}`, "YWJj"},
				{"mail_reply", `{"message_id":"original","message":{"subject":"Re: Visit","to":[{"address":"test@example.invalid"}],"cc":[],"bcc":[],"text":"confirmed"}}`, "accepted"},
				{"mail_search", fmt.Sprintf(`{"query":"confirmed","query_syntax":"%s"}`, k), "ticket"},
				{"mail_send", `{"message":{"subject":"Invoice","to":[{"address":"test@example.invalid"}],"cc":[],"bcc":[],"text":"Receipt"}}`, "accepted"},
				{"mail_list", `{"limit":1}`, "Invoice"},
			} {
				r, err := m.call(t, build, tc.op, tc.body)
				if err != nil || !json.Valid(r.Payload) || !strings.Contains(string(r.Payload), tc.expect) {
					t.Fatal(tc.op, err, string(r.Payload))
				}
			}
		})
	}
}
