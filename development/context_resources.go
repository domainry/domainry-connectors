package development

import (
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Context capabilities extend existing stateful providers without changing
// the meaning of the projection-only constructor inventory.
var contextual = map[string][]string{
	"accounting/quickbooks": {"list_accounts", "list_tax_codes", "cdc_sync"},
	calCom:                  {"list_event_types"}, calendly: {"list_event_types"}, feishuCalendar: {"fetch_meeting_content"},
	workspace:       {"sync_calendar", "sync_drive_file_refs", "sync_email_history"},
	graph:           {"sync_calendar", "sync_contacts", "sync_onedrive_file_refs", "sync_outlook_mail"},
	knowledge:       {"search", "fetch", "analysis_table_catalog", "analysis_table_read"},
	"logistics/dhl": {"quote_rates"}, "logistics/ups": {"quote_rates"}, "logistics/fedex": {"quote_rates"},
	"logistics/shopify_fulfillment": {"list_fulfillment_orders"},
	stripe:                          {"list_balance_transactions"}, "whatsapp/meta_cloud_api": {"list_templates"},
	"lead_source/tally": {}, "website_form/tally": {},
	"app_review/google_play_console": {"list_reviews"},
}

func init() {
	for _, v := range strings.Fields("asana jira linear monday netsuite odoo sap_business_one") {
		contextual["delivery_operations/"+v] = []string{"list_delivery_projects"}
	}
	for _, v := range strings.Fields("confluence help_scout_docs intercom_articles notion_docs readme zendesk_guide") {
		contextual["help_center/"+v] = []string{"list_collections"}
	}
}
func UsesBusinessContext(pair string) bool {
	_, ok := contextual[pair]
	return ok || UsesProjectData(pair)
}
func contextRead(pair, op string) bool { return slices.Contains(contextual[pair], op) }
func DevelopmentPath(pair, op string) string {
	if op == "test_connection" {
		return "probe"
	}
	if pair == "customer_feedback/delighted" {
		return "unsupported"
	}
	if contextRead(pair, op) || projectOperation(pair, op) {
		return "project"
	}
	if pair == pdf || pair == s3 || pair == localFiles {
		return "local"
	}
	if outbound(pair, op) || pair == smtp || pair == slack || pair == webhook {
		return "capture"
	}
	if supports(pair, op) {
		return "stateful"
	}
	if strings.HasPrefix(pair, "external_database/") || pair == "observability_compliance/prometheus" {
		return "dependency"
	}
	return "reference"
}
func (s *state) contextRead(p projectData, r sdk.CallRequest) (fields, error) {
	in, e := readInput(r.Payload)
	if e != nil {
		return nil, e
	}
	op := r.OperationKey

	id := p.external
	if id == "" {
		id = strconv.FormatUint(uint64(s.Clock), 10)
	}
	switch op {
	case "list_delivery_projects", "list_collections":
		return p.directory(r.ProviderKey, id, in)
	case "list_event_types":
		return p.eventTypes(s.Pair, id, in)
	case "fetch_meeting_content":
		b, ok := s.Slots[textField(in, "calendar_event_id")]
		start, e1 := time.Parse(time.RFC3339, textField(in, "start"))
		end, e2 := time.Parse(time.RFC3339, textField(in, "end"))
		if !ok || b.Cancelled || e1 != nil || e2 != nil || !b.Start.Equal(start) || !b.End.Equal(end) || textField(in, "meeting_no") != b.Meeting {
			return nil, denied
		}
		if end.Unix() > s.Clock {
			return fields{"status": "pending", "recording_status": "pending"}, nil
		}
		return fields{"status": "ready", "recording_status": "ready", "meeting_id": b.Meeting, "minute_title": b.Title, "duration_ms": fmt.Sprint(end.Sub(start).Milliseconds()), "transcript": b.Title, "transcript_format": "text"}, nil
	case "list_templates":
		return p.listTemplates(in, id)
	case "list_accounts", "list_tax_codes", "cdc_sync":
		return s.finance(p, op, in)
	case "list_balance_transactions":
		return s.balance(in)
	case "quote_rates":
		return rate(r.ProviderKey, objectField(in, "input"))
	case "list_fulfillment_orders":
		return s.fulfillmentOrder(p, in)
	case "list_reviews":
		if len(s.collection("reviews")) == 0 {
			id := s.id("review")
			s.collection("reviews")[id] = fields{"reviewId": id, "comments": []any{fields{"userComment": fields{"text": p.label(0), "starRating": 4, "lastModified": fields{"seconds": fmt.Sprint(s.Clock)}}}}}
		}
		return s.review(op, in)
	case "search", "fetch", "analysis_table_catalog", "analysis_table_read":
		return s.knowledgeRead(p, op, in)
	default:
		return s.syncResources(p, op, in, r.Connection)
	}
}

// Parent-bound records have separate namespaces even if native identifiers coincide.
func (s *state) scopedRecords(p projectData, r sdk.CallRequest) (any, error) {
	if s.Pair == "logistics/shopify_fulfillment" && p.OrderSource != "" {
		return s.shipment(p, r)
	}
	if bookingOperation(s.Pair, r.OperationKey) {
		in, err := readInput(r.Payload)
		if err != nil {
			return nil, err
		}
		return s.booking(r, in, p)
	}
	if p.external == "" || r.ConnectorKey != "delivery_operations" && r.ConnectorKey != "help_center" {
		return s.records(r)
	}
	in, e := readInput(r.Payload)
	if e != nil {
		return nil, e
	}
	name := "tasks"
	if r.ConnectorKey == "help_center" {
		name = "articles"
	}
	expected := p.external
	if r.ProviderKey == "readme" {
		expected = "category-" + expected
	}
	for _, k := range []string{"collection_id", "project_id", "project", "board_id"} {
		if x := in[k]; x != nil && fmt.Sprint(x) != expected {
			return nil, denied
		}
	}
	key := name + "@" + p.external
	table := s.collection(key)
	previous := s.Records[name]
	s.Records[name] = table
	defer func() {
		if previous == nil {
			delete(s.Records, name)
		} else {
			s.Records[name] = previous
		}
	}()
	return s.records(r)
}
func (s *state) finance(p projectData, op string, in fields) (fields, error) {
	if op != "cdc_sync" {
		kind := "Account"
		if op == "list_tax_codes" {
			kind = "TaxCode"
		}
		rows := []fields{{"Id": fingerprint(s.Namespace + kind), "Name": p.Objects[0].Name + " " + kind, "Active": true}}
		if raw := textField(in, "changed_since"); raw != "" {
			at, e := time.Parse(time.RFC3339, raw)
			if e != nil {
				return nil, denied
			}
			if at.Unix() > projectEpoch {
				rows = nil
			}
		}
		return fields{"QueryResponse": fields{kind: rows, "startPosition": 1, "maxResults": len(rows)}}, nil
	}
	since, e := time.Parse(time.RFC3339, textField(in, "changed_since"))
	if e != nil {
		return nil, denied
	}
	changes := []fields{}
	for _, kind := range strings.Split(textField(in, "entities"), ",") {
		if !slices.Contains([]string{"Customer", "Invoice", "Payment"}, kind) {
			return nil, denied
		}
		rows := []fields{}
		table := s.collection(kind)
		for _, id := range slices.Sorted(maps.Keys(table)) {
			row := table[id]
			stamp, e := time.Parse(time.RFC3339, textField(objectField(row, "MetaData"), "LastUpdatedTime"))
			if e == nil && stamp.After(since) {
				rows = append(rows, row)
			}
		}
		changes = append(changes, fields{kind: rows, "maxResults": len(rows)})
	}
	return fields{"CDCResponse": []fields{{"QueryResponse": changes}}, "time": stampAt(s.Clock)}, nil
}

// EventTarget describes only fixtures that can be seeded from declared models.
func EventTarget(pair string) []string {
	switch pair {
	case "event_webinar/zoom_webinar":
		return []string{"webinar", "get_webinar", "id"}
	case "ecommerce/shopify":
		return []string{"order", "", ""}
	case "customer_feedback/typeform":
		return []string{"form", "get_form", "id"}
	case "lead_source/tally", "website_form/tally":
		return []string{"form", "", ""}
	}
	return nil
}
