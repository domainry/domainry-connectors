package development

import "strings"

type QueryLimits struct {
	Filters      []string `json:"filters,omitempty"`
	Size         []string `json:"size,omitempty"`
	Maximum      int      `json:"maximum,omitempty"`
	Continuation string   `json:"continuation"`
}

// Capability describes execution, not evidence of live service access.
type Capability struct {
	Query     *QueryLimits     `json:"query,omitempty"`
	Reference *ReferencePolicy `json:"reference,omitempty"`
	Path      string           `json:"path"`
	Resource  string           `json:"resource,omitempty"`
	Faults    []string         `json:"faults,omitempty"`
}
type EventCapability struct {
	Type   string `json:"type"`
	Source string `json:"source"`
}

func Events(pair string) []EventCapability {
	a := adapter{pair: pair}
	var out []EventCapability
	for _, kind := range a.eventTypes() {
		source := "transition"
		if kind == a.fixtureType() {
			source = "inbound"
			if EventTarget(pair) != nil {
				source = "project"
			}
			if pair == calendly {
				source = "inbound_or_link"
			}
		}
		out = append(out, EventCapability{kind, source})
	}
	return out
}
func Describe(pair, op string) Capability {
	c := Capability{Path: DevelopmentPath(pair, op)}
	switch c.Path {
	case "unsupported", "probe":
		return c
	case "dependency":
		c.Resource = "isolated_connection"
	case "reference":
		c.Resource = "exact_sample"
		c.Reference = referencePolicy(pair)
	case "project":
		c.Resource = "authorized_projection"
	case "stateful":
		c.Resource = "connection_state"
	case "capture":
		c.Resource = "outbox"
	case "local":
		c.Resource = "local_execution"
	}
	switch op {
	case "list_balance_transactions":
		c.Resource = "payment_journal"
	case "list_fulfillment_orders":
		c.Resource = "order_lines"
	case "quote_rates":
		c.Resource = "shipment_request"
	case "fetch_meeting_content":
		c.Resource = "calendar_booking"
	case "list_templates":
		c.Resource = "message_template"
	case "list_accounts", "list_tax_codes", "cdc_sync":
		c.Resource = "accounting_ledger"
	case "list_event_types":
		c.Resource = "booking_service"
	case "list_delivery_projects", "list_collections":
		c.Resource = "authorized_parent"
	}
	if strings.HasPrefix(op, "sync_") && (pair == workspace || pair == graph) {
		c.Resource = "change_stream"
	}
	switch {
	case pair == "product_event/posthog" && op == "list_events":
		c.Query = &QueryLimits{Filters: []string{"after", "before", "distinct_id", "event"}, Size: []string{"limit"}, Maximum: 1000, Continuation: "offset"}
	case pair == "accounting/quickbooks" && strings.HasPrefix(op, "list_"):
		c.Query = &QueryLimits{Filters: []string{"changed_since"}, Size: []string{"limit"}, Maximum: 1000, Continuation: "none"}
	case strings.HasPrefix(pair, "delivery_operations/") && op == "list_delivery_items":
		c.Query = &QueryLimits{Size: []string{"page_size", "maxResults"}, Maximum: 100, Continuation: "reject_overflow"}
	case strings.HasPrefix(pair, "help_center/") && (op == "list_articles" || op == "search_articles") && c.Path == "stateful":
		c.Query = &QueryLimits{Size: []string{"page_size"}, Maximum: 100, Continuation: "reject_overflow"}
		if op == "search_articles" {
			c.Query.Filters = []string{"query"}
		}
		if pair == "help_center/zendesk_guide" {
			c.Query.Filters = append(c.Query.Filters, "locale")
		}
	}
	if pair == knowledge {
		c.Resource = "documents"
	}
	c.Faults = []string{"rejected", "timeout", "unavailable", "subscription_expired"}
	return c
}
