package development_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"testing"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
)

type templateHTTP struct {
	wireStub
	reply  []byte
	status string
}

func (w *templateHTTP) RoundTripHTTP(_ context.Context, r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, e := url.Parse(r.URL)
	if e != nil || r.Method != "GET" || u.Path != "/v23.0/company/message_templates" || u.Query().Get("status") != w.status {
		return sdk.HTTPResponse{}, fmt.Errorf("unexpected template request %s", r.URL)
	}
	return sdk.HTTPResponse{StatusCode: 200, Body: w.reply}, nil
}

func TestWhatsAppBusinessTemplateParity(t *testing.T) {
	build := constructors["whatsapp/meta_cloud_api"]
	const project = `{"demo":{"project":{"key":"delivery","objects":[{"key":"shipment","name":"Shipment","fields":{"title":"text","template_language":"text","template_name":"text","template_status":"text","template_body":"text","template_category":"text"}}]}}}`
	m := new(memory)
	simulated, e := dev.BindProject(build, "", project)(m)
	if e != nil {
		t.Fatal(e)
	}
	wire := new(templateHTTP)
	production, e := build(wire)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ name, language, status, body, record string }{
		{"dispatch", "zh_CN", "APPROVED", "发往 {{1}}，预计 {{2}} 到达", "north"},
		{"arrival", "es", "PAUSED", "Entrega {{1}}", "south"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sdk.Connection{TenantID: "t", Key: "demo", ConnectorKey: "whatsapp", ProviderKey: "meta_cloud_api", Config: map[string]any{"development_profile": "offline-v1"}}
			f := sdk.DevelopmentProjection{Action: "shipment.templates", Object: "shipment", Record: tc.record, Fields: map[string]any{"template_name": tc.name, "template_language": tc.language, "template_body": tc.body, "template_status": tc.status, "template_category": "UTILITY"}}
			ctx, err := sdk.WithDevelopmentProjection(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			call := func(adapter sdk.Adapter, op string, input any) (sdk.CallResult, error) {
				raw, _ := json.Marshal(input)
				r := sdk.CallRequest{Principal: sdk.Principal{TenantID: "t"}, ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Connection: c, OperationKey: op, RequestRef: "business", Payload: raw}
				for _, o := range adapter.Descriptor().Operations {
					if o.Key == op {
						r.Mode = o.Mode
						r.ContractSHA256 = o.ContractSHA256
					}
				}
				if adapter == production {
					r.Connection.Config = map[string]any{"phone_number_id": "phone", "business_account_id": "company"}
					r.Secrets = map[string]string{"access_token": "offline"}
				}
				return m.checkedRead(t, ctx, adapter, r)
			}
			id := (sdk.DevelopmentTarget{Tenant: "t", Connection: "demo", Object: "shipment", Record: tc.record}).ExternalReference()
			for _, filter := range []string{"", "APPROVED", "REJECTED"} {
				wire.status = filter
				rows := []any{}
				if filter == "" || filter == tc.status {
					rows = append(rows, map[string]any{"id": id, "name": tc.name, "language": tc.language, "status": tc.status, "category": "UTILITY", "components": []any{map[string]any{"type": "BODY", "text": tc.body}}})
				}
				wire.reply, _ = json.Marshal(map[string]any{"data": rows})
				read := func(adapter sdk.Adapter) map[string]any {
					result, err := call(adapter, "list_templates", map[string]string{"status": filter})
					if err != nil {
						t.Fatal(err)
					}
					var response map[string]any
					if json.Unmarshal(result.Payload, &response) != nil || response["templates"] == nil {
						t.Fatal(string(result.Payload))
					}
					return response
				}
				if a, b := read(production), read(simulated); !reflect.DeepEqual(a, b) {
					t.Fatal(a, b)
				}
			}
			for _, trial := range []struct {
				name, language string
				n              int
				ok             bool
			}{
				{tc.name, tc.language, 2, tc.status == "APPROVED"}, {tc.name, tc.language, 1, false}, {tc.name, "fr", 2, false}, {"unknown", tc.language, 2, false},
			} {
				params := []any{}
				for i := 0; i < trial.n; i++ {
					params = append(params, map[string]string{"type": "text", "text": "sample"})
				}
				before := bytes.Clone(m.data)
				_, err := call(simulated, "send_message", map[string]any{"recipient": "demo", "message": "notice", "provider_payload": map[string]any{"type": "template", "template": map[string]any{"name": trial.name, "language": map[string]string{"code": trial.language}, "components": []any{map[string]any{"type": "body", "parameters": params}}}}})
				if (err == nil) != trial.ok || err != nil && !bytes.Equal(before, m.data) {
					t.Fatal(trial, err)
				}
			}
		})
	}
}
