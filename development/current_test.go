package development

import (
	"bytes"
	"compress/zlib"
	sdk "github.com/domainry/domainry-connector-sdk"
	"testing"
)

func TestProjectedWarehouse(t *testing.T) {
	p := projectData{Objects: []projectObject{{Key: "plan", Fields: map[string]string{"title": "text", "budget": "integer"}}}, facts: sdk.DevelopmentProjection{Object: "plan", Fields: map[string]any{"title": "North", "budget": 7391, "token": "hidden"}}}
	for _, pair := range []string{"analytics_warehouse/bigquery", "external_database/snowflake"} {
		result, e := warehouse(p, pair, "sample_query", fields{"query": "SELECT * FROM plan LIMIT 3"})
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
