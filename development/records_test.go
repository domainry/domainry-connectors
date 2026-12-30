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
