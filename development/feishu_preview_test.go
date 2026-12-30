package development

import (
	sdk "github.com/domainry/domainry-connector-sdk"
	"testing"
)

func TestFeishuPreviewOptIn(t *testing.T) {
	const pair = "collaboration/feishu"
	for _, target := range []string{"", "other", "demo-sales"} {
		d := defaults{}
		if target != "" {
			d.PreviewTargets = []string{target}
		}
		if !d.valid(pair) {
			t.Fatal("invalid defaults")
		}
		st := state{Pair: pair, Inbox: []message{{Operation: "send_message"}}}
		d.preview(&st, sdk.CallRequest{OperationKey: "send_message", Payload: []byte(`{"recipient":"demo-sales","message":"Payment received","text":"fallback"}`)})
		got := st.Inbox[0].Detail
		if (target == "demo-sales") != (got != nil) || got != nil && got.Body != "Payment received" {
			t.Fatal("wrong disclosure", target)
		}
	}
}
