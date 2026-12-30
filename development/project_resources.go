package development

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connectors/recordquery"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// This is intentionally a projection over generated rows, not a SQL engine.
// Do not turn arbitrary SQL into a successful query.
var selectPreview = regexp.MustCompile("(?i)^select +([a-z0-9_, *]+) +from +([a-z0-9_]+)(?: +limit +([0-9]+))?;?$")

func warehouse(p projectData, pair, op string, in fields) (fields, error) {
	n := num(in, "max_rows", 100)
	if n < 1 || n > 1000 {
		return nil, denied
	}
	rows := []fields{}
	columns := []string{}
	dataset := textField(in, "dataset_id")
	if dataset == "" {
		dataset = textField(in, "schema")
	}
	if dataset == "" {
		dataset = "demo"
	}
	if op == "list_tables" {
		for _, o := range p.Objects {
			if strings.HasSuffix(pair, "/bigquery") {
				columns = []string{"project_id", "dataset_id", "table_id", "type"}
				rows = append(rows, fields{"project_id": p.Key, "dataset_id": dataset, "table_id": o.Key, "type": "TABLE"})
			} else {
				columns = []string{"TABLE_CATALOG", "TABLE_SCHEMA", "TABLE_NAME", "TABLE_TYPE"}
				rows = append(rows, fields{"TABLE_CATALOG": p.Key, "TABLE_SCHEMA": "PUBLIC", "TABLE_NAME": o.Key, "TABLE_TYPE": "BASE TABLE"})
			}
		}
	} else {
		statement := textField(in, "query")
		lookup, lookupErr := recordquery.Parse(statement)
		q := strings.Join(strings.Fields(statement), " ")
		if lookupErr == nil {
			q = "SELECT " + strings.Join(lookup.Columns, ",") + " FROM " + lookup.Table + " LIMIT 2"
		}
		if strings.EqualFold(strings.TrimSuffix(q, ";"), "select 1") {
			columns = []string{"1"}
			rows = []fields{{"1": 1}}
		} else {
			m := selectPreview.FindStringSubmatch(q)
			if m == nil {
				return nil, sdk.PermanentError("development.query_unsupported", denied)
			}
			for _, o := range p.Objects {
				if !strings.EqualFold(m[2], o.Key) {
					continue
				}
				if m[3] != "" {
					limit, e := strconv.Atoi(m[3])
					if e != nil || limit < 1 {
						return nil, denied
					}
					n = min(n, limit)
				}
				if p.current(o) && lookupErr != nil {
					return nil, sdk.PermanentError("development.record_filter_required", denied)
				}
				all := p.row(o, 0)
				if lookupErr == nil {
					if _, ok := all[lookup.Key].(string); !ok {
						return nil, denied
					}
				}
				if strings.TrimSpace(m[1]) == "*" {
					for k := range all {
						columns = append(columns, k)
					}
					slices.Sort(columns)
				} else {
					for _, k := range strings.Split(strings.ToLower(m[1]), ",") {
						k = strings.TrimSpace(k)
						if _, ok := all[k]; !ok {
							return nil, denied
						}
						columns = append(columns, k)
					}
				}
				count := 3
				if p.current(o) {
					count = 1
				}
				for i := 0; i < count; i++ {
					values := p.row(o, i)
					if lookupErr == nil && values[lookup.Key] != lookup.Value {
						continue
					}
					row := fields{}
					for _, k := range columns {
						row[k] = values[k]
					}
					rows = append(rows, row)
				}
			}
			if len(columns) == 0 {
				return nil, sdk.PermanentError("development.table_missing", denied)
			}
		}
	}
	total := len(rows)
	rows = rows[:min(n, total)]
	return fields{"columns": columns, "rows": rows, "row_count": len(rows), "truncated": total > n}, nil
}
func projectQuote(pair string, in fields) (fields, error) {
	v := objectField(in, "input")
	from, to := strings.ToUpper(textField(v, "origin")), strings.ToUpper(textField(v, "destination"))
	size, currency := strings.ToLower(textField(v, "container_type")), strings.ToUpper(textField(v, "currency"))
	count := num(v, "container_count", 0)
	if count < 1 || count > 10000 || from == "" || to == "" || currency == "" {
		return nil, denied
	}
	rate := map[string]int{"20gp": 1500, "40gp": 2100, "40hq": 2400, "40hc": 2400}[size]
	if rate == 0 {
		return nil, denied
	}
	switch from + "/" + to {
	case "CNSHA/USLAX", "SHANGHAI/LOS ANGELES", "上海/洛杉矶":
	case "CNSZX/DEHAM", "SHENZHEN/HAMBURG", "深圳/汉堡":
		rate += 600
	default:
		return nil, sdk.PermanentError("development.route_unavailable", denied)
	}
	if currency != "USD" {
		return nil, sdk.PermanentError("development.currency_unsupported", denied)
	}
	if weight := textField(v, "weight_kg"); weight != "" && pair == "logistics/freightos" {
		n, e := strconv.ParseFloat(weight, 64)
		if e != nil || n <= 0 || n > float64(count)*30000 || math.IsNaN(n) {
			return nil, denied
		}
		if n > float64(count)*15000 {
			rate += 200
		}
	}
	raw, _ := json.Marshal(v)
	ref := "dev_" + fingerprint(string(raw))
	quote := fields{"id": ref, "currency": currency, "amount": rate * count}
	return fields{"products": fields{"provider": strings.Split(pair, "/")[1], "trust_mode": "development", "request": v, "response_ref": ref, "provider_payload": fields{"response": fields{"queryId": ref, "quotes": []fields{quote}}}}}, nil
}
func clipProjectText(v string, n int) string {
	if n >= len(v) {
		return v
	}
	for n > 0 && !utf8.RuneStart(v[n]) {
		n--
	}
	return v[:n]
}
func (s *state) resourceCall(p projectData, op string, in fields) (fields, error) {
	o := p.Objects[0]
	query := textField(in, "query")
	rows := []fields{}
	switch s.Pair {
	case "analytics_warehouse/bigquery", "external_database/bigquery", "analytics_warehouse/snowflake", "external_database/snowflake":
		return warehouse(p, s.Pair, op, in)
	case "sso/oidc":
		for i := 0; i < p.count(); i++ {
			u := fixtureUser(p, i)
			rows = append(rows, fields{"sub": fmt.Sprintf("%s_%d", p.Key, i+1), "name": u["fullname"], "email": u["email"], "email_verified": true})
		}
		return fields{"users": rows}, nil
	case "map_address/nominatim":
		if op == "search_address" && query == "" {
			return nil, denied
		}
		for i, place := range []struct{ name, lat, lon, code string }{{"上海 Shanghai", "31.2304", "121.4737", "cn"}, {"深圳 Shenzhen", "22.5431", "114.0579", "cn"}, {"Los Angeles", "34.0522", "-118.2437", "us"}, {"Hamburg", "53.5511", "9.9937", "de"}, {"Tokyo 东京", "35.6762", "139.6503", "jp"}} {
			name := o.Name + " · " + place.name
			row := fields{"place_id": i + 1, "lat": place.lat, "lon": place.lon, "display_name": name, "address": fields{"country_code": place.code, "city": place.name}}
			if op == "reverse_geocode" && textField(in, "latitude") == place.lat && textField(in, "longitude") == place.lon {
				return fields{"result": row}, nil
			}
			codes := strings.ToLower(textField(in, "country_codes"))
			if matches(name, query) && (codes == "" || slices.Contains(strings.Split(codes, ","), place.code)) {
				rows = append(rows, row)
			}
		}
		if op == "reverse_geocode" {
			return nil, sdk.PermanentError("development.location_missing", denied)
		}
		page, _, e := pageRows(rows, in)
		return fields{"results": page}, e
	case "mcp_tool/mcp", "saas_tool/composio":
		name := textField(in, "tool_key")
		if s.Pair == "mcp_tool/mcp" {
			name = textField(in, "tool_name")
		}
		// Only expose tools derived from this connection's bound product actions.
		tools := []string{}
		for key, tool := range p.Tools {
			if op == "list_tools" || slices.Contains(tool.Operations, op) {
				tools = append(tools, key)
			}
			if name == key {
				if p.facts.Object != "" && p.facts.Object != tool.Object {
					return nil, denied
				}
				for _, obj := range p.Objects {
					if obj.Key == tool.Object {
						o = obj
						break
					}
				}
			}
		}
		slices.Sort(tools)
		if len(p.Tools) == 0 {
			tools = []string{"list_" + o.Key}
		}
		if op == "list_tools" {
			for _, k := range tools {
				rows = append(rows, fields{"name": k, "description": o.Name, "inputSchema": fields{"type": "object"}})
			}
			return fields{"tools": rows, "complete": true}, nil
		}
		if !slices.Contains(tools, name) {
			return nil, sdk.PermanentError("development.tool_not_allowed", denied)
		}
		args := objectField(in, "arguments")
		if in["arguments"] != nil && args == nil {
			return nil, denied
		}
		data := p.row(o, 0)
		if p.current(o) {
			for k, v := range args {
				if expected, ok := data[k]; ok && fmt.Sprint(v) != fmt.Sprint(expected) {
					return nil, sdk.PermanentError("development.tool_conflict", denied)
				}
			}
		}
		if s.Pair == "mcp_tool/mcp" {
			if in["approved"] != true {
				return nil, sdk.PermanentError("development.approval_required", denied)
			}
			b, _ := json.Marshal(data)
			return fields{"content": []fields{{"type": "text", "text": string(b)}}, "structuredContent": data, "isError": false}, nil
		}
		raw, _ := json.Marshal(args)
		return fields{"data": data, "log_id": "dev_" + fingerprint(name+string(raw))}, nil
	case "logistics/authorized_carrier_gateway", "logistics/freightos":
		return projectQuote(s.Pair, in)
	case "expense_ocr/llm_proxy":
		doc, mime := textField(in, "document"), textField(in, "mime_type")
		if !slices.Contains([]string{"application/pdf", "image/jpeg", "image/png", "image/tiff", "image/webp", "image/bmp", "image/gif"}, mime) {
			return nil, denied
		}
		raw, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(doc, "data:"+mime+";base64,"))
		if e != nil || len(raw) == 0 {
			return nil, denied
		}
		if mime != "application/pdf" {
			return nil, sdk.PermanentError("development.document_unsupported", denied)
		}
		return expense(raw)
	case "web/llm_proxy":
		if op == "web_search" && query == "" {
			return nil, denied
		}
		for _, obj := range p.Objects {
			url := "https://example.invalid/" + obj.Key
			body := obj.Name + " · " + obj.Key
			if op == "web_fetch" && textField(in, "url") == url {
				limit := num(in, "max_content_bytes", 65536)
				if limit < 1 {
					return nil, denied
				}
				return fields{"url": url, "requested_url": url, "title": obj.Name, "description": body, "content": clipProjectText(body, limit), "source_completeness": "unknown", "truncated": limit < len(body), "warnings": []string{"development"}}, nil
			}
			if matches(body, query) {
				limit := num(in, "max_excerpt_bytes", 4096)
				if limit < 1 {
					return nil, denied
				}
				rows = append(rows, fields{"url": url, "title": obj.Name, "excerpts": []string{clipProjectText(body, limit)}, "truncated": limit < len(body)})
			}
		}
		if op == "web_fetch" {
			return nil, sdk.PermanentError("development.url_not_allowed", denied)
		}
		page, next, e := pageRows(rows, in)
		return fields{"search_id": fingerprint(query), "items": page, "scope": "ranked_results", "truncated": next != "", "warnings": []string{}}, e
	case "openai/openai":
		input := textField(in, "input")
		if strings.TrimSpace(input) == "" || num(in, "max_output_tokens", 0) < 0 || num(in, "max_output_tokens", 0) > 1000000 {
			return nil, denied
		}
		for _, obj := range p.Objects {
			if p.facts.Object != "" {
				break
			}
			if matches(input, obj.Key) || matches(input, obj.Name) {
				o = obj
				break
			}
		}
		row := p.row(o, 0)
		if spec, ok := strings.CutPrefix(textField(in, "instructions"), "Return only JSON matching this schema: "); ok {
			var schema fields
			if len(spec) > 16384 || json.Unmarshal([]byte(spec), &schema) != nil {
				return nil, denied
			}
			if schema["type"] != "object" {
				return nil, denied
			}
			value, ok := projectResponse(schema, row, "", 0)
			if !ok {
				return nil, denied
			}
			row = value.(fields)
		}
		raw, _ := json.Marshal(row)
		txt := string(raw)
		if n := num(in, "max_output_tokens", 0); n > 0 && len([]rune(txt)) > n*4 {
			return nil, sdk.PermanentError("development.output_limit", denied)
		}
		id := "resp_dev_" + fingerprint(p.Key+input+textField(in, "instructions")+txt)
		return fields{"id": id, "status": "completed", "output_text": txt, "provider_response": fields{"id": id, "status": "completed", "output": []fields{{"type": "message", "role": "assistant", "content": []fields{{"type": "output_text", "text": txt}}}}}}, nil
	}
	return nil, denied
}

// Project one real record. Missing values are omitted so the same application
// schema rejects missing required fields in both builds.
func projectResponse(schema, row fields, key string, depth int) (any, bool) {
	if depth > 6 {
		return nil, false
	}
	switch schema["type"] {
	case "object":
		props := objectField(schema, "properties")
		if len(props) == 0 || len(props) > 32 {
			return nil, false
		}
		out := fields{}
		for name, spec := range props {
			node, _ := spec.(fields)
			if v, ok := projectResponse(node, row, name, depth+1); ok {
				out[name] = v
			}
		}
		return out, true
	case "array":
		value, ok := projectResponse(objectField(schema, "items"), row, key, depth+1)
		return []any{value}, ok
	case "integer", "number", "boolean", "string":
		value, ok := row[key]
		return value, ok
	}
	return nil, false
}
