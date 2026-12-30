package development_test

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
	"github.com/domainry/domainry-connectors/recordquery"
	"strings"
	"testing"
)

// Only the network edge is replaced. Use production encoding, decoding and
// SQL policy in both connector families, including Snowflake's uppercase names.
type warehouseWire struct {
	wireStub
	statement string
	calls     int
}

func (w *warehouseWire) RoundTripHTTP(_ context.Context, r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	w.calls++
	var body struct{ Query, Statement string }
	if err := json.Unmarshal(r.Body, &body); err != nil {
		return sdk.HTTPResponse{}, err
	}
	w.statement = body.Query
	response := `{"jobComplete":true,"schema":{"fields":[{"name":"title"},{"name":"amount"}]},"rows":[{"f":[{"v":"Robotics 1"},{"v":"100"}]}]}`
	if body.Statement != "" {
		w.statement = body.Statement
		response = `{"resultSetMetaData":{"rowType":[{"name":"TITLE"},{"name":"AMOUNT"}],"partitionInfo":[{"rowCount":1}]},"data":[["Robotics 1","100"]]}`
	}
	return sdk.HTTPResponse{StatusCode: 200, Body: []byte(response)}, nil
}
func TestWarehouseProductionAndScenarioQuery(t *testing.T) {
	for _, pair := range []string{"analytics_warehouse/bigquery", "external_database/bigquery", "analytics_warehouse/snowflake", "external_database/snowflake"} {
		t.Run(pair, func(t *testing.T) {
			build := constructors[pair]
			w := new(warehouseWire)
			real, err := build(w)
			if err != nil {
				t.Fatal(err)
			}
			sql, err := (recordquery.Lookup{Table: "course", Key: "title", Value: "Robotics 1", Columns: []string{"title", "amount"}}).SQL()
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"query": sql, "max_rows": 2})
			d := real.Descriptor()
			req := sdk.CallRequest{ConnectorKey: d.ConnectorKey, ProviderKey: d.ProviderKey, OperationKey: "sample_query", Mode: sdk.ModeCall, Payload: raw, RequestRef: "check", Secrets: map[string]string{"access_token": "offline", "token": "offline"}}
			for _, op := range d.Operations {
				if op.Key == req.OperationKey {
					req.ContractSHA256 = op.ContractSHA256
				}
			}
			req.Connection.Config = map[string]any{"base_url": "http://localhost:8080", "readonly": true, "max_rows": 100, "timeout_seconds": 30}
			if strings.HasSuffix(pair, "bigquery") {
				req.Connection.Config["project_id"] = "project-1"
				req.Connection.Config["dataset_id"] = "sales"
			} else {
				for k, v := range map[string]string{"account": "acme-org", "database": "SALES", "schema": "PUBLIC", "warehouse": "REPORTING", "role": "READER", "token_type": "OAUTH"} {
					req.Connection.Config[k] = v
				}
			}
			result, err := real.Call(t.Context(), req)
			if err != nil || w.calls != 1 || w.statement != sql {
				t.Fatal(err, w.calls, w.statement)
			}
			m := new(memory)
			offline, err := m.callWith(t, build, dev.BindProject(build, "", academy), req.OperationKey, string(raw))
			if err != nil {
				t.Fatal(err)
			}
			for _, payload := range [][]byte{result.Payload, offline.Payload} {
				var body struct {
					Rows      []map[string]any
					Count     int `json:"row_count"`
					Truncated bool
				}
				if json.Unmarshal(payload, &body) != nil || body.Count != 1 || body.Truncated || len(body.Rows) != 1 {
					t.Fatal(string(payload))
				}
				row := map[string]string{}
				for k, v := range body.Rows[0] {
					row[strings.ToLower(k)] = fmt.Sprint(v)
				}
				if len(row) != 2 || row["title"] != "Robotics 1" || row["amount"] != "100" {
					t.Fatal(row)
				}
			}
		})
	}
}
