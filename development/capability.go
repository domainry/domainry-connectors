package development

import "strings"

// Capability describes execution, not evidence of live service access.
type Capability struct {
	Path     string   `json:"path"`
	Resource string   `json:"resource,omitempty"`
	Faults   []string `json:"faults,omitempty"`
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
	if pair == knowledge {
		c.Resource = "documents"
	}
	c.Faults = []string{"rejected", "timeout", "unavailable", "subscription_expired"}
	return c
}
