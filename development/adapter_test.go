package development_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"github.com/domainry/domainry-connectors/providers/collaboration/slack"
	"github.com/domainry/domainry-connectors/providers/email/smtp"
	"github.com/domainry/domainry-connectors/providers/file_storage/s3"
	webhook "github.com/domainry/domainry-connectors/providers/webhook/http"
)

type memory struct{ data []byte }

func (*memory) RoundTripHTTP(context.Context, sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	panic("external HTTP")
}
func (*memory) ExecuteSQL(context.Context, sdk.SQLRequest) (sdk.SQLResult, error) {
	panic("external SQL")
}
func (*memory) ProbeScenario(context.Context) error { return nil }
func (m *memory) RunScenario(ctx context.Context, run func([]byte) ([]byte, error)) error {
	data, err := run(m.data)
	if err == nil {
		m.data = data
	}
	return err
}

func (m *memory) call(t *testing.T, build dev.Constructor, op, payload string) (sdk.CallResult, error) {
	t.Helper()
	return m.callWith(t, build, dev.Bind(build), op, payload)
}
func (m *memory) callWith(t *testing.T, build, offline dev.Constructor, op, payload string) (sdk.CallResult, error) {
	t.Helper()
	a, err := offline(m)
	if err != nil {
		t.Fatal(err)
	}
	reg := sdk.NewRegistry()
	if err := reg.Register(a); err != nil {
		t.Fatal(err)
	}
	reg.Freeze()
	d := a.Descriptor()
	real, err := build(&wireStub{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ = reg.Provider(d.ConnectorKey, d.ProviderKey)
	c := sdk.Connection{Key: "demo", TenantID: "t", ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, Config: map[string]any{"development_profile": "offline-v1"}}
	for _, o := range real.Descriptor().Operations {
		if o.Key == op {
			out, err := a.Call(t.Context(), sdk.CallRequest{ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Connection: c, Principal: sdk.Principal{TenantID: "t"}, OperationKey: op, Mode: o.Mode, ContractSHA256: o.ContractSHA256, Delivery: o.Mode != sdk.ModeCall, Payload: json.RawMessage(payload), RequestRef: "request"})
			if err == nil {
				t.Log("executed", d.ConnectorKey+"/"+d.ProviderKey, op)
			}
			return out, err
		}
	}
	return sdk.CallResult{}, errors.New("invalid test operation")
}

type wireStub struct{ memory }

func (*wireStub) SendSMTP(context.Context, sdk.SMTPRequest) (sdk.SMTPResult, error) {
	panic("external SMTP")
}

func TestDelivery(t *testing.T) {
	for _, tc := range []struct {
		build       dev.Constructor
		op, payload string
	}{
		{slack.New, "send_message", `{"recipient":"orders","message":"order-102"}`},
		{smtp.New, "send_email", `{"to":["buyer@example.invalid"],"subject":"order","text":"order-102"}`},
		{webhook.New, "send", `{"order":"order-102"}`},
	} {
		t.Run(tc.op, func(t *testing.T) {
			m := new(memory)
			if _, err := m.call(t, tc.build, tc.op, tc.payload); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(m.data), `"sequence":1`) {
				t.Fatal(string(m.data))
			}
		})
	}
}
func TestReadAfterWrite(t *testing.T) {
	m := new(memory)
	for _, tc := range []struct{ op, payload, want string }{
		{"put_text", `{"path":"invoice.txt","content":"order-102"}`, `"bytes":9`},
		{"get_text", `{"path":"invoice.txt"}`, `"content":"order-102"`},
		{"delete", `{"path":"invoice.txt"}`, `"deleted":true`},
	} {
		r, err := m.call(t, s3.New, tc.op, tc.payload)
		if err != nil || !strings.Contains(string(r.Payload), tc.want) {
			t.Fatal(tc.op, err, string(r.Payload))
		}
	}
	if _, err := m.call(t, s3.New, "get_text", `{"path":"invoice.txt"}`); err == nil {
		t.Fatal("deleted object still readable")
	}
}
