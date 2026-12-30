package development_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	dev "github.com/domainry/domainry-connectors/development"
)

const academy = `{"demo":{"project":{"key":"academy","objects":[{"key":"course","name":"Robotics","fields":{"title":"text","amount":"integer","state":"select:pending|paid"}}],"tools":{"lookup":{"object":"course","operations":["query_tool","call_tool","enqueue_tool","start_tool"]}}}}}`

func TestProjectScenarios(t *testing.T) {
	const quote = `{"input":{"origin":"CNSHA","destination":"USLAX","container_type":"40hq","container_count":2,"currency":"USD","weight_kg":"100"}}`
	const tool = `{"tool_key":"lookup","arguments":{}}`
	cases := map[string][2]string{
		"list_tables": {"{}", "rows"}, "sample_query": {`{"query":"SELECT title,state FROM course LIMIT 2"}`, "rows"},
		"reverse_geocode": {`{"latitude":"31.2304","longitude":"121.4737"}`, "result"}, "search_address": {`{"query":"Shanghai"}`, "results"},
		"list_users": {"{}", "users"}, "call_tool": {`{"tool_name":"lookup","approved":true}`, "structuredContent"}, "list_tools": {"{}", "tools"},
		"list_custom_audiences": {"{}", "data"}, "get_form": {`{"form_id":"course"}`, "id"}, "list_responses": {`{"form_id":"course"}`, "items"},
		"get_article": {`{"article_id":"article_1"}`, "title"}, "list_articles": {"{}", "items"}, "list_collections": {"{}", "items"}, "search_articles": {`{"query":"Robotics"}`, "items"},
		"list_courses": {"{}", "items"}, "list_enrolled_users": {`{"course_id":"1"}`, "items"}, "search_users": {`{"query":"Robotics"}`, "users"},
		"list_listings": {"{}", "results"}, "list_orders": {"{}", "results"}, "quote_rates": {quote, "products"},
		"parse_expense": {`{"document":"JVBERi0xLjQKMSAwIG9iago8PD4+CnN0cmVhbQpCVCAoU3VwcGxpZXI6IEFjbWUpIFRqIChUb3RhbCBVU0QgMzE5LjEzKSBUaiBFVAplbmRzdHJlYW0KZW5kb2JqCiUlRU9G","mime_type":"application/pdf"}`, "entities"}, "web_fetch": {`{"url":"https://example.invalid/course"}`, "content"}, "web_search": {`{"query":"Robotics"}`, "items"},
		"create_response": {`{"input":"course"}`, ""}, "generate_response": {`{"input":"course"}`, "output_text"},
		"get_accounts": {"{}", "accounts"}, "sync_transactions": {"{}", "added"}, "list_customers": {"{}", "data"}, "list_products": {"{}", "data"},
		"get_webinar": {`{"webinar_id":"100"}`, "topic"}, "list_registrants": {`{"webinar_id":"100"}`, "registrants"}, "list_webinars": {"{}", "webinars"},
		"enqueue_tool": {tool, ""}, "query_tool": {tool, "data"}, "start_tool": {tool, ""},
	}
	count, operations := 0, 0
	for pair, build := range constructors {
		if !dev.UsesProjectData(pair) {
			continue
		}
		count++
		real, e := build(&wireStub{})
		if e != nil {
			t.Fatal(e)
		}
		for _, op := range real.Descriptor().Operations {
			if op.Key == "test_connection" {
				continue
			}
			operations++
			t.Run(pair+"/"+op.Key, func(t *testing.T) {
				tc, ok := cases[op.Key]
				if !ok {
					t.Fatal("missing case")
				}
				if pair == "customer_feedback/trustpilot" {
					tc[0] = "{}"
				}
				if op.Key == "search_users" {
					tc[0] = `{"criteria":[]}`
				}
				if pair == "logistics/authorized_carrier_gateway" {
					tc[0] = strings.Replace(quote, `,"weight_kg":"100"`, "", 1)
				}
				if op.Key == "list_responses" {
					switch pair {
					case "customer_feedback/trustpilot":
						tc[1] = "reviews"
					case "customer_feedback/surveymonkey":
						tc[1] = "data"
					}
				}
				if pair == "ecommerce/shopify" {
					tc[1] = "data"
				}
				m := new(memory)
				offline := dev.BindProject(build, "", academy)
				out, err := m.callWith(t, build, offline, op.Key, tc[0])
				if err != nil {
					t.Fatal(err)
				}
				assertBusinessResponse(t, pair, op.Key, out.Payload)
				before := string(m.data)
				if _, err := m.callWith(t, build, offline, op.Key, `{"unknown_parameter":true}`); err == nil || string(m.data) != before {
					t.Fatal("unknown field changed scenario", err)
				}
				again, e := m.callWith(t, build, offline, op.Key, tc[0])
				if e != nil || out.ResponseRef == "" || again.ResponseRef != out.ResponseRef || string(out.Payload) != string(again.Payload) {
					t.Fatal("unstable replay", e)
				}
				if tc[1] == "" {
					if len(out.Payload) != 0 {
						t.Fatal("unexpected delivery body")
					}
					return
				}
				var body map[string]json.RawMessage
				if json.Unmarshal(out.Payload, &body) != nil || len(body[tc[1]]) == 0 || string(body[tc[1]]) == "[]" {
					t.Fatal(string(out.Payload))
				}
				if op.Key == "sample_query" && (!strings.Contains(string(out.Payload), "Robotics 2") || !strings.Contains(string(out.Payload), "paid")) {
					t.Fatal("missing model fields")
				}
			})
		}
	}
	if count != 24 || operations != 50 {
		t.Fatal(count, operations)
	}
}

func TestProjectChanges(t *testing.T) {
	for _, tc := range []struct{ pair, op, in, want string }{
		{"ecommerce/shopify", "list_orders", "{}", "Order/937"},
		{"customer_feedback/typeform", "list_responses", `{"form_id":"937"}`, "order-23"},
		{"event_webinar/zoom_webinar", "list_webinars", "{}", "started"},
		{"bank_reconciliation/plaid", "sync_transactions", "{}", `"modified":[{`},
	} {
		t.Run(tc.pair, func(t *testing.T) {
			m := new(memory)
			build := constructors[tc.pair]
			o := dev.BindProject(build, "", academy)
			a, e := o(m)
			if e != nil {
				t.Fatal(e)
			}
			change := func(raw string) {
				if err := a.(changer).ChangeScenario(t.Context(), "demo", []byte(raw)); err != nil {
					t.Fatal(err)
				}
			}
			read := func(in string) string {
				out, e := m.callWith(t, build, o, tc.op, in)
				if e != nil {
					t.Fatal(e)
				}
				return string(out.Payload)
			}
			var cursor string
			before := read(tc.in)
			if strings.Contains(before, tc.want) {
				t.Fatal(before)
			}
			if tc.op == "sync_transactions" {
				var page struct {
					Cursor string `json:"next_cursor"`
				}
				json.Unmarshal([]byte(before), &page)
				cursor = `{"cursor":"` + page.Cursor + `"}`
				if !strings.Contains(read(cursor), `"added":[]`) {
					t.Fatal("duplicate")
				}
				change(`{"action":"advance","seconds":86400}`)
				if !strings.Contains(read(cursor), tc.want) {
					t.Fatal("no correction")
				}
				change(`{"action":"advance","seconds":86400}`)
				if !strings.Contains(read(cursor), `"removed":[{`) {
					t.Fatal("no removal")
				}
			} else {
				change(`{"action":"receive","inbound":{"reference":"937","text":"order-23","answers":[{"type":"text","text":"order-23"}]}}`)
				if after := read(tc.in); !strings.Contains(after, tc.want) {
					t.Fatal(after)
				}
			}
			change(`{"action":"reset"}`)
			after := read(tc.in)
			if tc.op == "sync_transactions" {
				if _, e := m.callWith(t, build, o, tc.op, cursor); e == nil {
					t.Fatal("stale cursor")
				}
				if strings.Contains(after, tc.want) || strings.Contains(after, `"removed":[{`) || after == before {
					t.Fatal("reset must invalidate old cursors")
				}
			} else if after != before {
				t.Fatal("reset")
			}
		})
	}
}

func TestProjectDenials(t *testing.T) {
	for _, tc := range [][3]string{
		{"analytics_warehouse/bigquery", "sample_query", `{"query":"DELETE FROM course"}`},
		{"external_database/snowflake", "sample_query", `{"query":"SELECT * FROM hidden"}`},
		{"saas_tool/composio", "start_tool", `{"tool_key":"other"}`},
		{"mcp_tool/mcp", "call_tool", `{"tool_name":"lookup"}`},
		{"web/llm_proxy", "web_fetch", `{"url":"https://example.com/"}`},
		{"bank_reconciliation/plaid", "sync_transactions", `{"cursor":"bogus"}`},
		{"ecommerce/shopify", "list_orders", `{"after":"invalid"}`},
	} {
		m := new(memory)
		b := constructors[tc[0]]
		if _, e := m.callWith(t, b, dev.BindProject(b, "", academy), tc[1], tc[2]); e == nil {
			t.Error(tc)
		}
	}
}

func TestGeneratedInbound(t *testing.T) {
	for _, tc := range [][3]string{{"customer_feedback/typeform", "list_responses", `"form_id":"course"`}, {"ecommerce/shopify", "list_orders", "Order/1000"}, {"event_webinar/zoom_webinar", "list_webinars", "started"}} {
		m := new(memory)
		b := constructors[tc[0]]
		offline := dev.BindProject(b, "", academy)
		a, e := offline(m)
		if e != nil {
			t.Fatal(e)
		}
		if e := a.(changer).ChangeScenario(t.Context(), "demo", []byte(`{"action":"receive","inbound":{}}`)); e != nil {
			t.Fatal(e)
		}
		out, e := m.callWith(t, b, offline, tc[1], "{}")
		if e != nil || !strings.Contains(string(out.Payload), tc[2]) {
			t.Error(tc, e, string(out.Payload))
		}
	}
}

func TestProjectDeliveryPrivacy(t *testing.T) {
	m := new(memory)
	b := constructors["saas_tool/composio"]
	offline := dev.BindProject(b, "", academy)
	send := func(text string) error {
		_, e := m.callWith(t, b, offline, "enqueue_tool", `{"tool_key":"lookup","arguments":{"body":"`+text+`"}}`)
		return e
	}
	if send("private-content") != nil || send("private-content") != nil || send("conflict") == nil || strings.Contains(string(m.data), "private-content") {
		t.Fatal("delivery replay or content retention")
	}
	var state struct {
		Inbox []json.RawMessage `json:"inbox"`
	}
	if json.Unmarshal(m.data, &state) != nil || len(state.Inbox) != 1 {
		t.Fatal("duplicate effect")
	}
}

// Check values and their location, including resource links and monetary units.
func assertBusinessResponse(t *testing.T, pair, op string, raw []byte) {
	t.Helper()
	want := map[string]string{
		"list_tables": "rows.0.table_id=course", "sample_query": "rows.1.state=paid",
		"reverse_geocode": "result.address.country_code=cn", "search_address": "results.0.lat=31.2304",
		"list_users": "users.0.email_verified=true", "call_tool": "structuredContent.amount=100", "list_tools": "tools.0.name=lookup",
		"list_custom_audiences": "data.0.approximate_count_upper_bound=200", "get_form": "id=course", "list_responses": "items.0.answers.0.text=100",
		"get_article": "id=article_1", "list_articles": "items.0.collectionId=academy", "list_collections": "items.0.id=academy", "search_articles": "items.0.id=article_1",
		"list_courses": "items.0.id=1", "list_enrolled_users": "items.0.email=demo1@example.invalid", "search_users": "users.0.email=demo1@example.invalid",
		"list_listings": "results.0.listing_id=100", "list_orders": "results.0.transactions.0.listing_id=100",
		"quote_rates":   "products.provider_payload.response.quotes.0.amount=4800",
		"parse_expense": "text=Acme USD 319.13", "web_fetch": "requested_url=https://example.invalid/course", "web_search": "items.0.title=Robotics",
		"generate_response": "status=completed", "get_accounts": "accounts.0.name=Robotics", "sync_transactions": "added.0.iso_currency_code=USD",
		"list_customers": "data.customers.nodes.0.amountSpent.currencyCode=USD", "list_products": "data.products.nodes.0.variants.nodes.0.id=gid://shopify/ProductVariant/1",
		"get_webinar": "id=100", "list_registrants": "registrants.0.id=100_1", "list_webinars": "webinars.0.id=100",
		"query_tool": "data.title=Robotics 1",
	}[op]
	switch {
	case op == "list_tables" && strings.HasSuffix(pair, "snowflake"):
		want = "rows.0.TABLE_NAME=course"
	case op == "list_orders" && pair == "ecommerce/shopify":
		want = "data.orders.nodes.0.customer.id=gid://shopify/Customer/1"
	case op == "get_form" && pair == "customer_feedback/trustpilot":
		want = "score.trustScore=4.5"
	case op == "list_responses" && pair == "customer_feedback/trustpilot":
		want = "reviews.0.businessUnit.id=academy"
	case op == "list_responses" && pair == "customer_feedback/surveymonkey":
		want = "data.0.pages.0.questions.0.answers.0.text=100"
	case op == "create_response" || op == "enqueue_tool" || op == "start_tool":
		if len(raw) != 0 {
			t.Fatal("delivery returned synchronous payload")
		}
		return
	}
	path, expected, ok := strings.Cut(want, "=")
	var v any
	if !ok || json.Unmarshal(raw, &v) != nil {
		t.Fatal(op)
	}
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			i, e := strconv.Atoi(k)
			if e != nil || i >= len(x) {
				t.Fatal(want)
			}
			v = x[i]
		default:
			t.Fatal(path, k)
		}
	}
	if fmt.Sprint(v) != expected {
		t.Fatalf("expected %s, got %v", want, v)
	}
}
