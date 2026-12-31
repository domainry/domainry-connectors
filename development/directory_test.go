package development_test

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"reflect"
	"strings"
	"testing"
)

type directoryWire struct {
	wireStub
	path, body string
	hits       int
}

func (w *directoryWire) RoundTripHTTP(_ context.Context, r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	if !strings.Contains(r.URL, w.path) {
		return sdk.HTTPResponse{}, fmt.Errorf("unexpected directory URL %s", r.URL)
	}
	w.hits++
	return sdk.HTTPResponse{StatusCode: 200, Body: []byte(w.body)}, nil
}

// Compare business fields after the real provider's decoder. The HTTP fixtures
// are independent of the simulated output, including Odoo's bare array.
func TestDirectoryContract(t *testing.T) {
	type config = map[string]any
	const host = "http://localhost:8080"
	for _, d := range []struct {
		pair, path, rows, key, label, body string
		cfg                                config
	}{
		{"delivery_operations/asana", "/projects", "data", "gid", "name", `{"data":[{"gid":"ID","name":"LABEL"}]}`, config{"api_base_url": host, "workspace_gid": "w"}},
		{"delivery_operations/jira", "/project/search", "values", "id", "name", `{"values":[{"id":"ID","name":"LABEL"}]}`, config{"base_url": host, "account_email": "test@example.invalid", "project_key": "OPS"}},
		{"delivery_operations/linear", "/graphql", "data.projects.nodes", "id", "name", `{"data":{"projects":{"nodes":[{"id":"ID","name":"LABEL"}]}}}`, config{"endpoint": host + "/graphql", "team_id": "team"}},
		{"delivery_operations/monday", "/v2", "data.boards", "id", "name", `{"data":{"boards":[{"id":"ID","name":"LABEL"}]}}`, config{"endpoint": host + "/v2", "board_id": "1"}},
		{"delivery_operations/netsuite", "/job", "items", "id", "companyName", `{"items":[{"id":"ID","companyName":"LABEL"}]}`, config{"record_base_url": host + "/services/rest/record/v1", "project_id": "1"}},
		{"delivery_operations/odoo", "/project.project/search_read", "data", "id", "name", `[{"id":ID,"name":"LABEL"}]`, config{"api_base_url": host + "/json/2", "database": "demo"}},
		{"delivery_operations/sap_business_one", "/ProjectManagements", "value", "AbsEntry", "ProjectName", `{"value":[{"AbsEntry":ID,"ProjectName":"LABEL"}]}`, config{"service_root": host + "/b1s/v2", "company_id": "demo"}},
		{"help_center/confluence", "/spaces", "results", "id", "name", `{"results":[{"id":"ID","name":"LABEL"}]}`, config{"base_url": host, "email": "test@example.invalid", "space_id": "100", "space_key": "DOCS"}},
		{"help_center/notion_docs", "/search", "results", "id", "title", `{"results":[{"id":"ID","object":"data_source","title":[{"plain_text":"LABEL"}]}]}`, config{"base_url": host + "/v1", "data_source_id": "source", "notion_version": "2026-03-11"}},
		{"help_center/help_scout_docs", "/collections", "collections.items", "id", "name", `{"collections":{"items":[{"id":"ID","name":"LABEL"}]}}`, config{"base_url": host + "/v1", "collection_id": "1"}},
		{"help_center/intercom_articles", "/collections", "data", "id", "name", `{"data":[{"id":"ID","name":"LABEL"}]}`, config{"base_url": host, "api_version": "2.15"}},
		{"help_center/readme", "/categories/guides", "data", "slug", "title", `{"data":[{"slug":"category-ID","title":"LABEL"}]}`, config{"base_url": host + "/v2", "branch": "stable", "collection_id": "Guides"}},
		{"help_center/zendesk_guide", "/categories", "categories", "id", "name", `{"categories":[{"id":ID,"name":"LABEL"}]}`, config{"base_url": host, "email": "test@example.invalid"}},
	} {
		t.Run(d.pair, func(t *testing.T) {
			build := constructors[d.pair]
			w := &directoryWire{path: d.path}
			production, e := build(w)
			if e != nil {
				t.Fatal(e)
			}
			offline, e := dev.BindProject(build, "", academy)(new(memory))
			if e != nil {
				t.Fatal(e)
			}
			desc := offline.Descriptor()
			key := "list_delivery_projects"
			if desc.ConnectorKey == "help_center" {
				key = "list_collections"
			}
			conn := sdk.Connection{ConnectorKey: desc.ConnectorKey, ProviderKey: desc.ProviderKey, TenantID: "tenant", Key: "demo", Config: config{"development_profile": "offline-v1"}}
			req := sdk.CallRequest{ConnectorKey: desc.ConnectorKey, ProviderKey: desc.ProviderKey, Connection: conn, OperationKey: key, Mode: sdk.ModeCall, Principal: sdk.Principal{TenantID: "tenant"}, RequestRef: "dir", Payload: []byte("{}")}
			for _, op := range desc.Operations {
				if op.Key == key {
					req.ContractSHA256 = op.ContractSHA256
				}
			}
			previous := map[string]any{}
			for _, sample := range []struct{ record, label string }{{"a", "North"}, {"b", "North"}, {"a", "East"}, {"a", "East"}} {
				ctx, e := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Action: "course.directory", Object: "course", Record: sample.record, Fields: config{"title": sample.label}})
				if e != nil {
					t.Fatal(e)
				}
				id := (sdk.DevelopmentTarget{Tenant: "tenant", Connection: "demo", Object: "course", Record: sample.record}).ExternalReference()
				w.body = strings.NewReplacer("ID", id, "LABEL", sample.label).Replace(d.body)
				read := func(a sdk.Adapter) (any, string) {
					request := req
					if a == production {
						request.Connection.Config = d.cfg
						request.Secrets = map[string]string{"api_key": "offline", "access_token": "offline", "api_token": "offline"}
					}
					res, e := a.Call(ctx, request)
					if e != nil {
						t.Fatal(e)
					}
					var value any
					if e = json.Unmarshal(res.Payload, &value); e != nil {
						t.Fatal(e)
					}
					for _, name := range strings.Split(d.rows, ".") {
						obj, _ := value.(config)
						value = obj[name]
					}
					rows, _ := value.([]any)
					if len(rows) != 1 {
						t.Fatal(string(res.Payload))
					}
					row := rows[0].(config)
					title := row[d.label]
					if desc.ProviderKey == "notion_docs" {
						if row["object"] != "data_source" {
							t.Fatal(row)
						}
						title = title.([]any)[0].(config)["plain_text"]
					}
					return row[d.key], fmt.Sprint(title)
				}
				want, title := read(production)
				got, name := read(offline)
				if got == nil || !reflect.DeepEqual(want, got) || title != name || name != sample.label {
					t.Fatal(got, name, want, title)
				}
				if old, ok := previous[sample.record]; ok && old != got {
					t.Fatal("unstable key")
				}
				previous[sample.record] = got
			}
			if previous["a"] == previous["b"] || w.hits != 4 {
				t.Fatal(previous, w.hits)
			}
			req.Payload = []byte(`{"page_size":-2}`)
			if _, e := offline.Call(t.Context(), req); e == nil {
				t.Fatal("invalid page accepted")
			}
		})
	}
}
