package development_test

import (
	"encoding/json"
	"fmt"
	dev "github.com/domainry/domainry-connectors/development"
	"strings"
	"testing"
)

type business struct {
	t    *testing.T
	pair string
	m    memory
}

func (b *business) run(op, payload string, ok bool) string {
	b.t.Helper()
	before := string(b.m.data)
	out, err := b.m.call(b.t, constructors[b.pair], op, payload)
	if (err == nil) != ok || !ok && before != string(b.m.data) {
		b.t.Fatalf("%s %s expected %v got %v", b.pair, op, ok, err)
	}
	return string(out.Payload)
}
func (b *business) change(action, id string, ok bool) {
	b.t.Helper()
	a, err := dev.Bind(constructors[b.pair])(&b.m)
	if err != nil {
		b.t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"action": action, "id": id})
	if e := a.(changer).ChangeScenario(b.t.Context(), "demo", raw); (e == nil) != ok {
		b.t.Fatal(action, id, e)
	}
}
func TestRecordJourneys(t *testing.T) {
	for provider, key := range map[string]string{"jira": "summary", "linear": "title", "asana": "name", "monday": "item_name", "netsuite": "title", "odoo": "name", "sap_business_one": "ProjectName"} {
		t.Run(provider, func(t *testing.T) {
			b := business{t: t, pair: "delivery_operations/" + provider}
			b.run("update_delivery_item", `{"item_key":"1","fields":{"name":"ghost"}}`, false)
			id := "1"
			if provider == "jira" {
				id = "DEV-1"
			}
			create := b.run("create_delivery_item", fmt.Sprintf(`{"fields":{%q:"initial"}}`, key), true)
			if !strings.Contains(create, id) {
				t.Fatal(create)
			}
			b.run("update_delivery_item", fmt.Sprintf(`{"item_key":%q,"fields":{%q:"updated"}}`, id, key), true)
			state := "7"
			if provider == "asana" {
				state = "completed"
			}
			b.run("transition_delivery_item", fmt.Sprintf(`{"item_key":%q,"transition_id":%q}`, id, state), true)
			out := b.run("list_delivery_items", "{}", true)
			if !strings.Contains(out, "updated") || strings.Contains(out, "initial") {
				t.Fatal(out)
			}
		})
	}
	for provider, input := range map[string]string{"confluence": `{"title":"initial","status":"current"}`, "notion_docs": `{"properties":{"Title":{"title":[]}}}`, "readme": `{"title":"initial","slug":"1"}`, "zendesk_guide": `{"article":{"title":"initial","locale":"en-us"}}`, "intercom_articles": `{"title":"initial","author_id":123}`, "help_scout_docs": `{"name":"initial","text":"body"}`} {
		t.Run(provider, func(t *testing.T) {
			b := business{t: t, pair: "help_center/" + provider}
			b.run("get_article", `{"article_id":"1"}`, false)
			b.run("create_article", `{"collection_id":"4","input":`+input+"}", true)
			patch := `{"title":"revised"}`
			switch provider {
			case "zendesk_guide":
				patch = `{"article":{"label_names":["revised"]}}`
			case "notion_docs":
				patch = `{"properties":{"revised":{"title":[]}}}`
			case "help_scout_docs":
				patch = `{"name":"revised"}`
			}
			b.run("update_article", `{"article_id":"1","input":`+patch+"}", true)
			for op, args := range map[string]string{"get_article": `{"article_id":"1"}`, "list_articles": "{}", "search_articles": `{"query":"revised"}`} {
				if out := b.run(op, args, true); !strings.Contains(out, "revised") {
					t.Fatal(out)
				}
			}
			if strings.Contains(b.run("search_articles", `{"query":"missing"}`, true), "revised") {
				t.Fatal("unfiltered")
			}
		})
	}
	b := business{t: t, pair: "support/zendesk"}
	b.run("create_ticket", `{"subject":"order-1"}`, true)
	b.run("update_ticket", `{"ticket_id":"1","status":"closed"}`, true)
	b.run("update_ticket", `{"ticket_id":"1","status":"open"}`, false)
	if !strings.Contains(b.run("get_ticket", `{"ticket_id":"1"}`, true), "closed") || !strings.Contains(b.run("list_tickets", "{}", true), "order-1") {
		t.Fatal("lost ticket")
	}
}

func TestArticleLocaleSelection(t *testing.T) {
	b := business{t: t, pair: "help_center/zendesk_guide"}
	b.run("create_article", `{"collection_id":"4","input":{"article":{"title":"Draft"}}}`, false)
	for _, locale := range []string{"en-us", "zh-cn"} {
		b.run("create_article", fmt.Sprintf(`{"collection_id":"4","input":{"article":{"title":"Manual %s","locale":%q}}}`, locale, locale), true)
	}
	b.run("get_article", `{"article_id":"1","locale":"zh-cn"}`, false)
	b.run("get_article", `{"article_id":"1","locale":"en-US"}`, true)
	for op, in := range map[string]string{"list_articles": `{"locale":"zh-cn"}`, "search_articles": `{"query":"Manual","locale":"zh-cn"}`} {
		out := b.run(op, in, true)
		if !strings.Contains(out, "Manual zh-cn") || strings.Contains(out, "Manual en-us") {
			t.Fatal(out)
		}
	}
}

func TestCollectionPageBoundaries(t *testing.T) {
	b := business{t: t, pair: "product_event/posthog"}
	for _, name := range []string{"one", "two", "three"} {
		b.run("capture_event", fmt.Sprintf(`{"event":%q,"distinct_id":"a"}`, name), true)
	}
	b.run("capture_event", `{"event":"other","distinct_id":"b"}`, true)
	page := b.run("list_events", `{"distinct_id":"a","limit":2}`, true)
	if !strings.Contains(page, "offset=2") || strings.Contains(page, "other") || strings.Contains(page, `"one"`) {
		t.Fatal(page)
	}
	last := b.run("list_events", `{"distinct_id":"a","limit":2,"offset":2}`, true)
	if !strings.Contains(last, `"one"`) || !strings.Contains(last, `"next":null`) || strings.Contains(last, `"two"`) {
		t.Fatal(last)
	}
	b.run("list_events", `{"limit":1001}`, false)
	b.run("list_events", `{"offset":-1}`, false)
	if empty := b.run("list_events", `{"offset":999,"limit":1000}`, true); !strings.Contains(empty, `"results":[]`) {
		t.Fatal(empty)
	}
	b = business{t: t, pair: "delivery_operations/jira"}
	for _, name := range []string{"first", "second"} {
		b.run("create_delivery_item", fmt.Sprintf(`{"fields":{"summary":%q}}`, name), true)
	}
	b.run("list_delivery_items", `{"maxResults":1}`, false)
	b.run("list_delivery_items", `{"cursor":"unsupported"}`, false)
	b.run("list_delivery_items", `{"maxResults":2}`, true)
	b = business{t: t, pair: "help_center/zendesk_guide"}
	for _, name := range []string{"first", "second"} {
		b.run("create_article", fmt.Sprintf(`{"collection_id":"4","input":{"article":{"title":%q,"locale":"en-us"}}}`, name), true)
	}
	b.run("list_articles", `{"page_size":1}`, false)
	b.run("search_articles", `{"query":"second","page_size":1}`, true)
	b.run("list_articles", `{"updated_since":"2026-01-01T00:00:00Z"}`, false)
}
