package development

import (
	"bytes"
	"compress/zlib"
	"encoding/json"
	sdk "github.com/domainry/domainry-connector-sdk"
	"testing"
)

func TestProjectedWarehouse(t *testing.T) {
	p := projectData{Objects: []projectObject{{Key: "plan", Fields: map[string]string{"title": "text", "budget": "integer"}}}, facts: sdk.DevelopmentProjection{Object: "plan", Fields: map[string]any{"title": "North", "budget": 7391, "token": "hidden"}}}
	for _, pair := range []string{"analytics_warehouse/bigquery", "external_database/bigquery", "analytics_warehouse/snowflake", "external_database/snowflake"} {
		if _, e := warehouse(p, pair, "sample_query", fields{"query": "SELECT * FROM plan LIMIT 3"}); e == nil {
			t.Fatal("unscoped record read")
		}
		wrong, e := warehouse(p, pair, "sample_query", fields{"query": "SELECT title,budget FROM plan WHERE title = 'South' LIMIT 2"})
		if e != nil || wrong["row_count"] != 0 {
			t.Fatal("unrelated row", wrong, e)
		}
		result, e := warehouse(p, pair, "sample_query", fields{"query": "SELECT title,budget FROM plan WHERE title = 'North' LIMIT 2"})
		if e != nil {
			t.Fatal(e)
		}
		rows := result["rows"].([]fields)
		if len(rows) != 1 || rows[0]["title"] != "North" || rows[0]["budget"] != 7391 || rows[0]["token"] != nil {
			t.Fatal(rows)
		}
		if _, e := warehouse(p, pair, "sample_query", fields{"query": "SELECT token FROM plan"}); e == nil {
			t.Fatal("unknown column")
		}
	}
}
func TestExpenseDocument(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n<< /Filter /FlateDecode >>\nstream\n")
	w := zlib.NewWriter(&b)
	w.Write([]byte("BT <537570706c6965723a2041636d65> Tj (Total USD 317.29) Tj ET"))
	w.Close()
	b.WriteString("\nendstream\n%%EOF")
	out, e := expense(b.Bytes())
	if e != nil || out["text"] != "Acme USD 317.29" {
		t.Fatal(out, e)
	}
	if _, e := expense([]byte("abc")); e == nil {
		t.Fatal("invented expense")
	}
}

func TestIndependentBankHistoryAndRefund(t *testing.T) {
	p := projectData{Key: "sale", Objects: []projectObject{{Key: "order", Name: "Order"}}}
	s := state{Clock: projectEpoch, Namespace: "test"}
	b, e := s.bank(p, "sync_transactions", fields{})
	if e != nil {
		t.Fatal(e)
	}
	s.Clock += 5 * 86400
	later, e := s.bank(p, "sync_transactions", fields{"cursor": b["next_cursor"]})
	if e != nil {
		t.Fatal(e)
	}
	added := later["added"].([]fields)
	if len(added) != 3 || added[0]["amount"].(float64)+added[2]["amount"].(float64) != 0 || added[1]["amount"] != 3.60 {
		t.Fatal(later)
	}
	shop, e := s.shop(p, "list_orders", fields{})
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(shop)
	if !bytes.Contains(raw, []byte("REFUNDED")) || !bytes.Contains(raw, []byte("ProductVariant/1")) {
		t.Fatal(string(raw))
	}
}

func TestEmptyFeedbackRequestUsesConnectionResource(t *testing.T) {
	p := projectData{Key: "desk", Objects: []projectObject{{Key: "course", Name: "Course", Fields: map[string]string{"title": "text"}}}, facts: sdk.DevelopmentProjection{Object: "course", Record: "local-record", Fields: map[string]any{"title": "Glaze"}}, external: "1123"}
	for _, provider := range []string{"typeform", "surveymonkey", "trustpilot"} {
		s := state{Pair: "customer_feedback/" + provider}
		req := fields{}
		form, err := s.feedback(p, "get_form", req)
		if err != nil || len(req) != 0 {
			t.Fatal(provider, err)
		}
		if provider == "trustpilot" {
			if form["id"] != p.Key {
				t.Fatal(form)
			}
		} else if form["id"] != p.external || form["title"] != "Glaze" {
			t.Fatal(form)
		}
	}
}

func TestModelBoundaryAndNestedResponse(t *testing.T) {
	p := projectData{Key: "demo", Objects: []projectObject{{Key: "order", Name: "Order", Fields: map[string]string{"title": "text", "amount": "integer", "state": "select:new|done"}}}}
	for _, bad := range []sdk.DevelopmentProjection{
		{Object: "unknown"}, {Object: "order", Fields: fields{"secret": "private"}}, {Object: "order", Fields: fields{"amount": 1.1}},
		{Object: "order", Fields: fields{"amount": "500"}}, {Object: "order", Fields: fields{"state": "wrong"}},
	} {
		if p.applyProjection(bad, sdk.Connection{}) == nil {
			t.Fatal(bad)
		}
	}
	row := fields{"title": "Tea", "amount": 123.0}
	if err := p.applyProjection(sdk.DevelopmentProjection{Object: "order", Fields: row}, sdk.Connection{}); err != nil {
		t.Fatal(err)
	}
	s := state{Pair: "openai/openai"}
	out, err := s.resourceCall(p, "generate_response", fields{"input": "order", "instructions": `Return only JSON matching this schema: {"type":"object","properties":{"rows":{"type":"array","items":{"type":"object","properties":{"amount":{"type":"integer"},"state":{"type":"string"}}}}}}`})
	if err != nil || out["output_text"] != `{"rows":[{"amount":123}]}` {
		t.Fatal(err, out)
	}
}
