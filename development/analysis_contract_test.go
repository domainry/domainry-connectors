package development_test

import (
	"bytes"
	"encoding/json"
	"testing"

	sdk "github.com/domainry/domainry-connector-sdk"
	kb "github.com/domainry/domainry-connector-sdk/providers/knowledge_base/http_api"
	dev "github.com/domainry/domainry-connectors/development"
)

func TestAnalysisTableNativeContract(t *testing.T) {
	const pair = "knowledge_base/http_api"
	memory := new(memory)
	a, err := dev.BindProject(constructors[pair], "", academy)(memory)
	if err != nil {
		t.Fatal(err)
	}
	c := sdk.Connection{ConnectorKey: "knowledge_base", ProviderKey: "http_api", Key: "demo", TenantID: "north", Config: map[string]any{"development_profile": "offline-v1"}}
	record := "winter"
	amount := float64(42)
	call := func(op string, input any, ok bool) []byte {
		t.Helper()
		facts := sdk.DevelopmentProjection{Object: "course", Record: record, Action: "course.analysis", Fields: map[string]any{"title": "Drawing", "amount": amount}}
		ctx, err := sdk.WithDevelopmentProjection(t.Context(), facts)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range a.Descriptor().Operations {
			if d.Key != op {
				continue
			}
			payload, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(memory.data)
			out, err := memory.checkedRead(t, ctx, a, sdk.CallRequest{ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Connection: c, Principal: sdk.Principal{IsAuthenticated: true, TenantID: c.TenantID, UserID: "owner"}, OperationKey: op, Mode: d.Mode, ContractSHA256: d.ContractSHA256, RequestRef: "analysis-" + record, Payload: payload})
			if (err == nil) != ok || err != nil && !bytes.Equal(memory.data, before) {
				t.Fatalf("%s expected success %t got %v, %s", op, ok, err, out.Payload)
			}
			return out.Payload
		}
		t.Fatal(op)
		return nil
	}
	catalog := func() kb.AnalysisTableReadInput {
		t.Helper()
		var list kb.AnalysisTableCatalogOutput
		if json.Unmarshal(call("analysis_table_catalog", kb.AnalysisTableCatalogInput{}, true), &list) != nil || len(list.Tables) != 1 || list.KBID != "local" || list.Provider != "http_api" {
			t.Fatal(list)
		}
		meta := list.Tables[0]
		if meta.Name != "Drawing" || meta.DocID == "" || !meta.Complete || meta.RowCount != 1 || len(meta.Columns) != 2 {
			t.Fatal(meta)
		}
		return kb.AnalysisTableReadInput{DocID: meta.DocID, DatasetKey: meta.DatasetKey, Generation: meta.Generation, DefinitionVersion: meta.DefinitionVersion, DataVersion: meta.DataVersion, Fields: []string{"amount", "title"}, Limit: 1}
	}
	const read = "analysis_table_read"
	check := func(query kb.AnalysisTableReadInput, want string) {
		t.Helper()
		raw := call(read, query, true)
		var out kb.AnalysisTableReadOutput
		if !bytes.Equal(raw, call(read, query, true)) || json.Unmarshal(raw, &out) != nil || len(out.Rows) != 1 || len(out.Rows[0]) != 2 || out.Rows[0][0] == nil || *out.Rows[0][0] != want || out.Rows[0][1] == nil || *out.Rows[0][1] != "Drawing" || out.NextOffset != nil || out.Generation != query.Generation || len(out.ContentSHA256) != 64 {
			t.Fatal(string(raw))
		}
	}
	first := catalog()
	check(first, "42")
	for _, page := range []struct{ offset, limit int }{{0, 0}, {1, 1}} {
		q := first
		q.Limit, q.Offset = page.limit, page.offset
		var empty kb.AnalysisTableReadOutput
		if json.Unmarshal(call(read, q, true), &empty) != nil || empty.Rows == nil || len(empty.Rows) != 0 || empty.Offset != page.offset {
			t.Fatal(empty)
		}
	}
	for _, change := range []func(*kb.AnalysisTableReadInput){
		func(q *kb.AnalysisTableReadInput) { q.Fields = []string{"title", "amount"} },
		func(q *kb.AnalysisTableReadInput) { q.Fields = []string{"amount", "amount"} },
		func(q *kb.AnalysisTableReadInput) { q.Fields = []string{"secret"} },
		func(q *kb.AnalysisTableReadInput) { q.Fields = nil },
		func(q *kb.AnalysisTableReadInput) { q.Limit = 501 },
		func(q *kb.AnalysisTableReadInput) { q.DocID = "other" },
		func(q *kb.AnalysisTableReadInput) { q.Generation = "old" },
	} {
		invalid := first
		change(&invalid)
		call(read, invalid, false)
	}
	call(read, struct{}{}, false)
	amount = 57
	call(read, first, false)
	second := catalog()
	if first.DocID != second.DocID || first.DataVersion == second.DataVersion {
		t.Fatal(first, second)
	}
	check(second, "57")
	record = "summer"
	call(read, second, false)
	if catalog().DocID == second.DocID {
		t.Fatal("same-title records share a document")
	}
	record = "winter"
	c.TenantID = "south"
	call(read, second, false)
	c.TenantID = "north"
	check(second, "57")
}
