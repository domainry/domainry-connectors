package development

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// A record action is authorized for one parent. Never widen the list to
// records previously visited by other actions on the same connection.
func (p projectData) directory(provider, id string, in fields) (fields, error) {
	label := p.label(0)
	status := strings.ToLower(textField(p.facts.Fields, "status"))
	archived := status == "archived"
	visible := true
	offset := 0
	locale := strings.ToLower(textField(p.facts.Fields, "locale"))
	if locale == "" {
		locale = "en-us"
	}
	for k, v := range in {
		if v == nil || v == "" {
			continue
		}
		switch k {
		case "page_size", "maxResults", "limit", "top":
			n, e := strconv.Atoi(fmt.Sprint(v))
			maxSize := 100
			switch provider {
			case "confluence":
				maxSize = 250
			case "intercom_articles":
				maxSize = 150
			case "readme":
				maxSize = 0
			}
			if e != nil || n < 0 || n > maxSize {
				return nil, denied
			}
		case "page", "offset", "startAt", "skip":
			n, e := strconv.Atoi(fmt.Sprint(v))
			if e != nil || n < 0 {
				return nil, denied
			}
			if k == "page" && n > 0 {
				n--
			}
			if n > 0 {
				offset = n
				visible = false
			}
		case "query", "search":
			visible = visible && matches(label, textField(in, k))
		case "archived":
			visible = visible && v == archived
		case "status":
			switch textField(in, k) {
			case "live":
				visible = visible && !archived
			case "archived":
				visible = visible && archived
			case "deleted":
				visible = false
			default:
				return nil, denied
			}
		case "locale":
			if provider != "zendesk_guide" {
				return nil, denied
			}
			visible = visible && strings.EqualFold(textField(in, k), locale)
		case "board_ids":
			ids, ok := v.([]any)
			if !ok || len(ids) != 1 || fmt.Sprint(ids[0]) != id {
				return nil, denied
			}
		default:
			// Unsupported cursors and query dialects must not yield a fake page.
			return nil, denied
		}
	}
	rows := func(row fields) []fields {
		if !visible {
			return []fields{}
		}
		return []fields{row}
	}
	row := fields{"id": id, "name": label}
	state := "active"
	if archived {
		state = "archived"
	}
	switch provider {
	case "asana":
		return fields{"data": rows(fields{"gid": id, "name": label, "archived": archived, "resource_type": "project"}), "next_page": nil}, nil
	case "jira":
		row["key"] = "PRJ" + id
		row["archived"] = archived
		total := 1
		if !visible && offset == 0 {
			total = 0
		}
		return fields{"values": rows(row), "isLast": true, "total": total, "startAt": offset}, nil
	case "linear":
		row["state"] = state
		return fields{"data": fields{"projects": fields{"nodes": rows(row), "pageInfo": fields{"hasNextPage": false, "endCursor": nil}}}}, nil
	case "monday":
		row["state"] = state
		return fields{"data": fields{"boards": rows(row)}}, nil
	case "netsuite":
		items := rows(fields{"id": id, "companyName": label, "isInactive": archived})
		return fields{"items": items, "count": len(items), "offset": offset, "hasMore": false}, nil
	case "odoo":
		row["id"] = json.Number(id)
		row["active"] = !archived
		return fields{"data": rows(row)}, nil
	case "sap_business_one":
		return fields{"value": rows(fields{"AbsEntry": json.Number(id), "ProjectName": label})}, nil
	case "confluence":
		row["key"] = "SPACE" + id
		return fields{"results": rows(row)}, nil
	case "notion_docs":
		return fields{"object": "list", "results": rows(fields{"object": "data_source", "id": id, "title": []fields{{"type": "text", "plain_text": label, "text": fields{"content": label}}}}), "has_more": false, "next_cursor": nil}, nil
	case "help_scout_docs":
		items := rows(row)
		return fields{"collections": fields{"items": items, "page": 1, "pages": 1, "count": len(items)}}, nil
	case "zendesk_guide":
		row["id"] = json.Number(id)
		row["locale"] = locale
		return fields{"categories": rows(row), "meta": fields{"has_more": false}, "links": fields{"next": nil}}, nil
	case "readme":
		return fields{"data": rows(fields{"slug": "category-" + id, "title": label})}, nil
	case "intercom_articles":
		return fields{"data": rows(row), "type": "list"}, nil
	}
	return nil, denied
}
