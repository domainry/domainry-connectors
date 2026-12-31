package development

import (
	"bytes"
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type fields = map[string]any

func objectField(m fields, k string) fields { v, _ := m[k].(fields); return v }
func textField(m fields, k string) string   { v, _ := m[k].(string); return strings.TrimSpace(v) }
func readInput(data []byte) (fields, error) {
	var in fields
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if !json.Valid(data) || d.Decode(&in) != nil || in == nil {
		return nil, denied
	}
	return in, nil
}

type collection map[string]fields

func (s *state) collection(name string) collection {
	if s.Records == nil {
		s.Records = map[string]collection{}
	}
	if s.Records[name] == nil {
		s.Records[name] = collection{}
	}
	return s.Records[name]
}

func (c collection) page(in fields) ([]fields, error) {
	for _, key := range []string{"cursor", "offset", "nextPageToken", "jql", "fields", "provider_filter", "domain", "filter", "updated_since", "startAt", "skip", "q"} {
		if v, ok := in[key]; ok && fmt.Sprint(v) != "" && fmt.Sprint(v) != "0" {
			return nil, denied
		}
	}
	limit := 100
	for _, key := range []string{"page_size", "maxResults", "limit", "top"} {
		if v, ok := in[key]; ok {
			n, err := strconv.Atoi(fmt.Sprint(v))
			if err != nil || n < 1 || n > 100 {
				return nil, denied
			}
			limit = n
		}
	}
	out := []fields{}
	for _, id := range slices.Sorted(maps.Keys(c)) {
		row := c[id]
		if q := textField(in, "query"); q != "" {
			raw, _ := json.Marshal(row)
			if !strings.Contains(strings.ToLower(string(raw)), strings.ToLower(q)) {
				continue
			}
		}
		// These adapters cannot supply a native continuation token. Do not
		// tell a caller it has the last page when a matching row was omitted.
		if len(out) == limit {
			return nil, sdk.PermanentError("development.pagination_unsupported", denied)
		}
		out = append(out, row)
	}
	return out, nil
}

func recordOperation(pair, op string) bool {
	if bookingOperation(pair, op) || lifecycle(pair, op) {
		return true
	}
	switch pair {
	case "accounting/quickbooks":
		return slices.Contains([]string{"create_customer", "update_customer", "create_invoice", "update_invoice", "create_payment", "list_payments", "list_customers", "list_invoices"}, op)
	case "product_event/posthog":
		return op == "capture_event" || op == "list_events"
	case "app_review/google_play_console":
		return op == "reply_review" || op == "list_reviews"
	case "support/zendesk":
		return slices.Contains([]string{"get_ticket", "update_ticket", "create_ticket", "list_tickets"}, op)
	case "delivery_operations/asana", "delivery_operations/jira", "delivery_operations/monday", "delivery_operations/linear", "delivery_operations/odoo", "delivery_operations/sap_business_one", "delivery_operations/netsuite":
		return slices.Contains([]string{"create_delivery_item", "list_delivery_items", "transition_delivery_item", "update_delivery_item"}, op)
	case "help_center/confluence", "help_center/help_scout_docs", "help_center/intercom_articles", "help_center/notion_docs", "help_center/readme", "help_center/zendesk_guide":
		return slices.Contains([]string{"get_article", "create_article", "list_articles", "update_article", "search_articles"}, op)
	}
	return false
}
func (s *state) records(r sdk.CallRequest) (any, error) {
	in, err := readInput(r.Payload)
	if err != nil {
		return nil, err
	}
	if bookingOperation(s.Pair, r.OperationKey) {
		return s.booking(r, in, projectData{})
	}
	if lifecycle(s.Pair, r.OperationKey) {
		return s.executeFlow(r)
	}
	switch r.ConnectorKey {
	case "accounting":
		return s.books(r.OperationKey, in)
	case "product_event":
		return s.product(r.OperationKey, in)
	case "app_review":
		return s.collection("reviews").review(r.OperationKey, in, s.Clock)
	case "delivery_operations":
		return s.task(r.ProviderKey, r.OperationKey, in)
	case "help_center":
		return s.article(r.ProviderKey, r.OperationKey, in)
	case "support":
		return s.ticket(r.OperationKey, in)
	}
	return nil, denied
}
func (s *state) ticket(op string, in fields) (fields, error) {
	tickets := s.collection("tickets")
	id := textField(in, "ticket_id")
	row := tickets[id]
	switch op {
	case "list_tickets":
		rows, err := tickets.page(in)
		return fields{"tickets": rows, "count": len(rows)}, err
	case "create_ticket":
		if textField(in, "subject") == "" || in["id"] != nil {
			return nil, denied
		}
		id = s.newRecordNumber(tickets)
		row = in
		row["id"] = s.Sequence
		if row["status"] == nil {
			row["status"] = "new"
		}
		tickets[id] = row
	case "update_ticket":
		delete(in, "ticket_id")
		if row == nil || row["status"] == "closed" || len(in) == 0 || in["id"] != nil {
			return nil, denied
		}
		maps.Copy(row, in)
	}
	if row == nil || !slices.Contains([]string{"new", "open", "pending", "hold", "solved", "closed"}, textField(row, "status")) {
		return nil, denied
	}
	return fields{"ticket": row}, nil
}
func (s *state) article(provider, op string, in fields) (fields, error) {
	articles := s.collection("articles")
	if op == "list_articles" || op == "search_articles" {
		if op == "search_articles" && textField(in, "query") == "" {
			return nil, denied
		}
		if locale := textField(in, "locale"); locale != "" {
			if provider != "zendesk_guide" {
				return nil, denied
			}
			selected := collection{}
			for id, v := range articles {
				if strings.EqualFold(textField(v, "locale"), locale) {
					selected[id] = v
				}
			}
			articles = selected
		}
		rows, err := articles.page(in)
		if err != nil {
			return nil, err
		}
		key := map[string]string{"confluence": "results", "help_scout_docs": "items", "notion_docs": "results", "intercom_articles": "data", "readme": "data", "zendesk_guide": "articles"}[provider]
		if provider == "zendesk_guide" && op == "search_articles" {
			key = "results"
		}
		return fields{key: rows}, nil
	}
	id := textField(in, "article_id")
	row := articles[id]
	if locale := textField(in, "locale"); locale != "" && (provider != "zendesk_guide" || !strings.EqualFold(textField(row, "locale"), locale)) {
		return nil, denied
	}
	change := objectField(in, "input")
	if provider == "zendesk_guide" {
		change = objectField(change, "article")
		if op == "create_article" && textField(change, "locale") == "" {
			return nil, denied
		}
	}
	switch op {
	case "create_article":
		if textField(in, "collection_id") == "" || len(change) == 0 {
			return nil, denied
		}
		title := "title"
		if provider == "help_scout_docs" {
			title = "name"
		}
		if provider == "notion_docs" {
			if len(objectField(change, "properties")) == 0 {
				return nil, denied
			}
		} else if textField(change, title) == "" {
			return nil, denied
		}
		s.Sequence++
		id = strconv.FormatInt(s.Sequence, 10)
		row = change
		switch provider {
		case "zendesk_guide":
			row["id"] = s.Sequence
		case "readme":
			id = textField(row, "slug")
			if id == "" {
				return nil, denied
			}
		default:
			row["id"] = id
		}
		if articles[id] != nil {
			return nil, denied
		}
		articles[id] = row
	case "update_article":
		if row == nil || len(change) == 0 || change["id"] != nil || provider == "readme" && change["slug"] != nil && change["slug"] != id {
			return nil, denied
		}
		maps.Copy(row, change)
	}
	if row == nil {
		return nil, denied
	}
	if provider == "zendesk_guide" || provider == "help_scout_docs" {
		return fields{"article": row}, nil
	}
	return row, nil
}
func (s *state) task(provider, op string, in fields) (fields, error) {
	tasks := s.collection("tasks")
	if op == "list_delivery_items" {
		rows, err := tasks.page(in)
		if err != nil {
			return nil, err
		}
		switch provider {
		case "jira":
			return fields{"issues": rows, "isLast": true}, nil
		case "linear":
			return fields{"data": fields{"issues": fields{"nodes": rows, "pageInfo": fields{"hasNextPage": false}}}}, nil
		case "monday":
			return fields{"data": fields{"boards": []fields{{"items_page": fields{"items": rows}}}}}, nil
		case "netsuite":
			return fields{"items": rows, "count": len(rows)}, nil
		case "sap_business_one":
			return fields{"value": rows}, nil
		default:
			return fields{"data": rows}, nil
		}
	}
	id := textField(in, "item_key")
	row := tasks[id]
	change := objectField(in, "fields")
	if change == nil {
		change = objectField(in, "input")
	}
	create := op == "create_delivery_item"
	if op == "transition_delivery_item" {
		status := textField(in, "transition_id")
		if status == "" {
			return nil, denied
		}
		switch provider {
		case "jira":
			change = fields{"status": fields{"id": status}}
		case "linear":
			change = fields{"state": fields{"id": status}}
		case "asana":
			if status != "incomplete" && status != "completed" {
				return nil, denied
			}
			change = fields{"completed": status != "incomplete"}
		case "odoo":
			v, err := strconv.Atoi(status)
			if err != nil || v <= 0 {
				return nil, denied
			}
			change = fields{"stage_id": v}
		case "netsuite":
			change = fields{"status": fields{"id": status}}
		case "sap_business_one":
			change = fields{"ProjectStatus": status}
		case "monday":
			change = fields{"column_values": fields{"status": fields{"label": status}}}
		default:
			change = fields{"status": status}
		}
	}
	if len(change) == 0 {
		return nil, denied
	}
	for _, k := range []string{"id", "key", "identifier", "gid", "AbsEntry"} {
		if _, ok := change[k]; ok {
			return nil, denied
		}
	}
	if create {
		id = s.newRecordNumber(tasks)
		row = fields{"id": id}
		switch provider {
		case "jira":
			id = "DEV-" + id
			row["key"] = id
			row["fields"] = fields{}
		case "asana":
			row = fields{"gid": id, "completed": false}
		case "linear":
			row["identifier"] = "DEV-" + id
		case "odoo":
			row["id"] = s.Sequence
		case "sap_business_one":
			row = fields{"AbsEntry": s.Sequence}
		}
		tasks[id] = row
	}
	if row == nil {
		return nil, denied
	}
	if provider == "jira" {
		maps.Copy(objectField(row, "fields"), change)
	} else {
		maps.Copy(row, change)
	}
	switch provider {
	case "asana":
		return fields{"data": row}, nil
	case "jira":
		if create {
			return fields{"key": id, "id": row["id"]}, nil
		}
		return fields{}, nil
	case "linear":
		key := "issueUpdate"
		if create {
			key = "issueCreate"
		}
		return fields{"data": fields{key: fields{"success": true, "issue": row}}}, nil
	case "monday":
		key := "change_multiple_column_values"
		if create {
			key = "create_item"
		}
		return fields{"data": fields{key: row}}, nil
	case "odoo":
		if create {
			return fields{"data": row["id"]}, nil
		}
		return fields{"data": true}, nil
	}
	return row, nil
}

func (s *state) newRecordNumber(rows collection) string {
	for {
		s.Sequence++
		id := strconv.FormatInt(s.Sequence, 10)
		if rows[id] == nil {
			return id
		}
	}
}
