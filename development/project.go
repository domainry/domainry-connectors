package development

import (
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Project metadata contains no records, credentials, example prompts or environment values.
type projectData struct {
	FormKeys    map[string]string `json:"form_keys,omitempty"`
	facts       sdk.DevelopmentProjection
	external    string
	order       string
	OrderSource string                 `json:"order_source,omitempty"`
	Tools       map[string]projectTool `json:"tools,omitempty"`
	Key         string                 `json:"key"`
	Objects     []projectObject        `json:"objects"`
}
type projectTool struct {
	Object     string   `json:"object"`
	Operations []string `json:"operations"`
}
type projectObject struct {
	Key    string            `json:"key"`
	Name   string            `json:"name"`
	Fields map[string]string `json:"fields"`
}

var formKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

var identifier = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

func (p *projectData) valid() bool {
	if p == nil {
		return true
	}
	if p.Key == "" || len(p.Key) > 128 || len(p.Objects) < 1 || len(p.Objects) > 16 {
		return false
	}
	if p.FormKeys != nil {
		if len(p.Objects) != 1 || len(p.FormKeys) != len(p.Objects[0].Fields) {
			return false
		}
		used := map[string]bool{}
		for field, alias := range p.FormKeys {
			if !formKey.MatchString(alias) || used[alias] || p.Objects[0].Fields[field] == "" {
				return false
			}
			used[alias] = true
		}
	}
	if len(p.Tools) > 32 {
		return false
	}
	for k := range p.Tools {
		if !identifier.MatchString(k) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, o := range p.Objects {
		if !identifier.MatchString(o.Key) || seen[o.Key] || o.Name == "" || len(o.Name) > 256 || len(o.Fields) > 32 {
			return false
		}
		seen[o.Key] = true
		for k, v := range o.Fields {
			if !identifier.MatchString(k) || len(v) > 100 {
				return false
			}
		}
	}
	for _, tool := range p.Tools {
		if !seen[tool.Object] || len(tool.Operations) == 0 || len(tool.Operations) > 4 {
			return false
		}
		for _, op := range tool.Operations {
			if !identifier.MatchString(op) {
				return false
			}
		}
	}
	return true
}

// Explicit operations: future provider methods must not silently gain a simulator.
var scenarios = map[string][]string{
	"analytics_warehouse/bigquery":         {"list_tables", "sample_query"},
	"external_database/bigquery":           {"list_tables", "sample_query"},
	"analytics_warehouse/snowflake":        {"list_tables", "sample_query"},
	"external_database/snowflake":          {"list_tables", "sample_query"},
	"map_address/nominatim":                {"reverse_geocode", "search_address"},
	"sso/oidc":                             {"list_users"},
	"mcp_tool/mcp":                         {"call_tool", "list_tools"},
	"ads_audience/meta_ads":                {"list_custom_audiences"},
	"customer_feedback/surveymonkey":       {"get_form", "list_responses"},
	"customer_feedback/trustpilot":         {"get_form", "list_responses"},
	"customer_feedback/typeform":           {"get_form", "list_responses"},
	"help_center/gitbook":                  {"get_article", "list_articles", "list_collections", "search_articles"},
	"lms/moodle":                           {"list_courses", "list_enrolled_users", "search_users"},
	"lms/talentlms":                        {"list_courses", "list_enrolled_users", "search_users"},
	"marketplace/etsy":                     {"list_listings", "list_orders"},
	"logistics/authorized_carrier_gateway": {"quote_rates"},
	"logistics/freightos":                  {"quote_rates"},
	"expense_ocr/llm_proxy":                {"parse_expense"},
	"web/llm_proxy":                        {"web_fetch", "web_search"},
	"openai/openai":                        {"create_response", "generate_response"},
	"bank_reconciliation/plaid":            {"get_accounts", "sync_transactions"},
	"ecommerce/shopify":                    {"list_customers", "list_orders", "list_products"},
	"event_webinar/zoom_webinar":           {"get_webinar", "list_registrants", "list_webinars"},
	"saas_tool/composio":                   {"enqueue_tool", "query_tool", "start_tool"},
}

// UsesProjectData tells project generators which connections accept model metadata.
func UsesProjectData(pair string) bool { return len(scenarios[pair]) != 0 }

func projectOperation(pair, op string) bool { return slices.Contains(scenarios[pair], op) }
func (d defaults) projectFor(pair string) projectData {
	if d.Project != nil {
		return *d.Project
	}
	k := strings.Split(pair, "/")[0]
	return projectData{Key: "demo", Objects: []projectObject{{Key: k, Name: k, Fields: map[string]string{"title": "text", "amount": "integer"}}}}
}

// A user may supply a business reference without editing an event envelope.
func (p projectData) seedInbound(s *state, v *inbound) {
	index := 0
	if v.Reference == "" && (s.Pair == "lead_source/tally" || s.Pair == "website_form/tally") {
		index = s.FormSubmissions
		s.FormSubmissions++
	}
	if v.Text == "" {
		v.Text = p.label(index)
	}
	switch s.Pair {
	case "event_webinar/zoom_webinar":
		if v.Reference == "" {
			v.Reference = "100"
		}
	case "ecommerce/shopify":
		if v.Reference == "" {
			v.Reference = strconv.FormatUint(uint64(s.Sequence)+1000, 10)
		}
	case "lead_source/tally", "website_form/tally", "customer_feedback/typeform":
		o := p.Objects[0]
		if v.Reference == "" {
			v.Reference = o.Key
			v.newSubmission = s.Pair == "lead_source/tally" || s.Pair == "website_form/tally"
		}
		if len(v.Answers) == 0 && (p.FormKeys == nil || v.newSubmission) {
			keys := []string{}
			for k := range o.Fields {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if len(keys) == 0 && p.FormKeys == nil {
				keys = []string{"title"}
			}
			row := p.row(o, index)
			for _, k := range keys {
				value := fmt.Sprint(row[k])
				if k == "title" || k == "label" || k == "name" {
					value = v.Text
				} else if row[k] == nil {
					continue
				}
				if s.Pair != "customer_feedback/typeform" {
					typ := map[string]string{"integer": "INPUT_NUMBER", "number": "INPUT_NUMBER", "boolean": "CHECKBOXES", "email": "INPUT_EMAIL", "date": "INPUT_DATE"}[o.Fields[k]]
					if typ == "" {
						typ = "INPUT_TEXT"
					}
					answer := row[k]
					if typ == "INPUT_TEXT" {
						answer = value
					}
					v.Answers = append(v.Answers, fields{"key": k, "label": k, "type": typ, "value": answer})
					continue
				}
				v.Answers = append(v.Answers, fields{"type": "text", "text": value, "field": fields{"id": k, "ref": k}})
			}
		}
	}
}
func (p projectData) current(o projectObject) bool {
	return p.facts.Object == o.Key
}
func (p projectData) label(i int) string {
	if i == 0 {
		for _, key := range []string{"title", "name", "label"} {
			if v, ok := p.facts.Fields[key].(string); ok && v != "" {
				return v
			}
		}
	}
	o := p.Objects[i%len(p.Objects)]
	return fmt.Sprintf("%s %d", o.Name, 1+i/len(p.Objects))
}
func (p projectData) count() int { return max(3, len(p.Objects)) }
func (p projectData) row(o projectObject, i int) fields {
	if p.current(o) && i == 0 {
		row := fields{}
		if p.external != "" {
			row["id"] = p.external
		}
		for k, v := range p.facts.Fields {
			if _, ok := o.Fields[k]; ok {
				row[k] = v
			}
		}
		return row
	}
	row := fields{"id": fmt.Sprintf("%s_%d", o.Key, i+1)}
	for k, kind := range o.Fields {
		switch kind {
		case "integer", "number", "decimal", "money":
			row[k] = 100 * (i + 1)
		case "boolean":
			row[k] = i%2 == 0
		case "email":
			row[k] = fmt.Sprintf("demo%d@example.invalid", i+1)
		case "date":
			row[k] = fmt.Sprintf("2026-01-%02d", i+1)
		case "datetime":
			row[k] = "2026-01-01T00:00:00Z"
		default:
			if strings.HasPrefix(kind, "select:") {
				opts := strings.Split(kind[7:], "|")
				row[k] = opts[i%len(opts)]
			} else {
				row[k] = fmt.Sprintf("%s %d", o.Name, i+1)
			}
		}
	}
	return row
}
func num(in fields, k string, fallback int) int {
	if _, ok := in[k]; !ok {
		return fallback
	}
	n, err := strconv.Atoi(fmt.Sprint(in[k]))
	if err != nil {
		return -1
	}
	return n
}
func matches(value, query string) bool {
	return strings.Contains(strings.ToLower(value), strings.ToLower(strings.TrimSpace(query)))
}
func stampAt(t int64) string { return time.Unix(t, 0).UTC().Format(time.RFC3339) }
func pageRows(rows []fields, in fields) ([]fields, string, error) {
	size := num(in, "page_size", num(in, "limit", 100))
	offset := num(in, "offset", 0)
	for _, k := range []string{"cursor", "after", "next_page_token", "before"} {
		v := textField(in, k)
		if v == "" {
			continue
		}
		if !strings.HasPrefix(v, "page_") {
			return nil, "", denied
		}
		n, e := strconv.Atoi(v[5:])
		if e != nil || n < 0 || n > len(rows) {
			return nil, "", denied
		}
		offset = n
		if k == "before" {
			rows = rows[:n]
			offset = max(0, n-size)
		}
	}
	if offset < 0 || size < 1 || size > 1000 {
		return nil, "", denied
	}
	offset = min(offset, len(rows))
	end := min(offset+size, len(rows))
	next := ""
	if end < len(rows) {
		next = fmt.Sprintf("page_%d", end)
	}
	return rows[offset:end], next, nil
}
func (s *state) projectCall(p projectData, r sdk.CallRequest) (sdk.CallResult, error) {
	in, err := readInput(r.Payload)
	if err != nil {
		return sdk.CallResult{}, err
	}
	op := r.OperationKey
	if r.Mode != sdk.ModeCall && !r.Delivery {
		return sdk.CallResult{}, denied
	}
	var out fields
	switch s.Pair {
	case "ecommerce/shopify", "bank_reconciliation/plaid", "event_webinar/zoom_webinar":
		out, err = s.journey(p, op, in)
	case "customer_feedback/typeform", "customer_feedback/trustpilot", "customer_feedback/surveymonkey", "marketplace/etsy", "lms/moodle", "lms/talentlms", "ads_audience/meta_ads", "help_center/gitbook":
		out, err = s.directory(p, op, in)
	default:
		out, err = s.resourceCall(p, op, in)
	}
	if err != nil {
		return sdk.CallResult{}, err
	}
	ref := "dev_" + fingerprint(s.Namespace+"/"+op+"/"+r.RequestRef)
	if r.Mode != sdk.ModeCall {
		// Only store digests. Replaying the same delivery must not enqueue a second effect.
		digest := fingerprint(string(r.Payload))
		for _, m := range s.Inbox {
			if m.Source == ref {
				if m.Text != digest {
					return sdk.CallResult{}, denied
				}
				return sdk.CallResult{ResponseRef: ref}, nil
			}
		}
		w := wire{state: s, op: op, source: ref}
		w.record("", digest, len(r.Payload))
		return sdk.CallResult{ResponseRef: ref}, nil
	}
	raw, err := json.Marshal(out)
	return sdk.CallResult{Payload: raw, ResponseRef: ref}, err
}

// Never silently replace a missing record or a differently typed field with
// the first generated sample. SDK projections pass through a JSON boundary.
func (p *projectData) applyProjection(facts sdk.DevelopmentProjection, c sdk.Connection) error {
	for i, o := range p.Objects {
		if o.Key != facts.Object {
			continue
		}
		for key, value := range facts.Fields {
			kind := o.Fields[key]
			valid := false
			switch v := value.(type) {
			case float64:
				valid = kind == "number" || kind == "integer" && v >= -9007199254740991 && v <= 9007199254740991 && v == float64(int64(v))
			case bool:
				valid = kind == "boolean"
			case string:
				valid = kind == "text" || kind == "select" || strings.HasPrefix(kind, "select:") && slices.Contains(strings.Split(kind[7:], "|"), v)
			}
			if !valid {
				return sdk.PermanentError("development.projection_field_invalid", denied)
			}
		}
		p.Objects = append([]projectObject(nil), p.Objects...)
		p.Objects[0], p.Objects[i] = p.Objects[i], p.Objects[0]
		p.facts = facts
		if facts.Record != "" {
			if identifier.MatchString(p.OrderSource) {
				p.order = (sdk.DevelopmentTarget{Tenant: c.TenantID, Connection: p.OrderSource, Object: o.Key, Record: facts.Record}).ExternalReference()
			}
			p.external = (sdk.DevelopmentTarget{Tenant: c.TenantID, Connection: c.Key, Object: o.Key, Record: facts.Record}).ExternalReference()
		}
		return nil
	}
	return sdk.PermanentError("development.projection_object_missing", denied)
}

// Form values originate either in a typed create action or a signed selection
// of the current record. Never fill missing fields on an existing record.
func (p projectData) mapForm(v *inbound) error {
	if p.FormKeys == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, a := range v.Answers {
		key := textField(a, "key")
		alias := p.FormKeys[key]
		if alias == "" || seen[key] {
			return denied
		}
		seen[key] = true
		typ := p.Objects[0].Fields[key]
		switch x := a["value"].(type) {
		case bool:
			if typ != "boolean" {
				return denied
			}
			a["type"] = "CHECKBOXES"
		case string:
			if typ != "text" {
				return denied
			}
			a["type"] = "INPUT_TEXT"
		case int, int64:
			if typ != "integer" && typ != "number" {
				return denied
			}
			a["type"] = "INPUT_NUMBER"
		case float64:
			if typ != "number" && (typ != "integer" || x != float64(int64(x)) || x > 9007199254740991 || x < -9007199254740991) {
				return denied
			}
			a["type"] = "INPUT_NUMBER"
		default:
			return denied
		}
		a["key"] = alias
	}
	if len(seen) != len(p.FormKeys) {
		return denied
	}
	return nil
}
