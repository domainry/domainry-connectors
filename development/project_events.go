package development

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Event history is already scoped and retained by Integration. Read accepted
// events too: acknowledging a webhook must not delete the corresponding order.
func (s *state) journey(p projectData, op string, in fields) (fields, error) {
	switch s.Pair {
	case "bank_reconciliation/plaid":
		return s.bank(p, op, in)
	case "ecommerce/shopify":
		return s.shop(p, op, in)
	default:
		return s.webinars(p, op, in)
	}
}

const projectEpoch int64 = 1767225600

func (s *state) bank(p projectData, op string, in fields) (fields, error) {
	account := "acct_" + fingerprint(p.Key+s.Namespace)
	if op == "get_accounts" {
		return fields{"accounts": []fields{{"account_id": account, "name": p.Objects[0].Name, "type": "depository", "subtype": "checking", "balances": fields{"current": 1250, "available": 1250, "iso_currency_code": "USD"}}}, "item": fields{"item_id": p.Key}}, nil
	}
	// The first two entries are available on day zero. Advancing the
	// development clock one day at a time reveals a correction and a removal.
	end := 2 + min(5, int((s.Clock-projectEpoch)/86400))
	start := 0
	prefix := "sync_" + fingerprint(account) + "_"
	if c := textField(in, "cursor"); c != "" {
		n, e := strconv.Atoi(strings.TrimPrefix(c, prefix))
		if !strings.HasPrefix(c, prefix) || e != nil || n < 0 || n > end {
			return nil, denied
		}
		start = n
	}
	count := num(in, "count", 100)
	if count < 1 || count > 500 {
		return nil, denied
	}
	stop := min(end, start+count)
	out := fields{"added": []fields{}, "modified": []fields{}, "removed": []fields{}, "next_cursor": prefix + strconv.Itoa(stop), "has_more": stop < end, "accounts": []fields{{"account_id": account, "name": p.Objects[0].Name}}}
	for i := start; i < stop; i++ {
		kind := []string{"added", "added", "modified", "removed", "added", "added", "added"}[i]
		t := fields{"account_id": account, "transaction_id": fmt.Sprintf("%s_tx_%d", account, i%2+1)}
		if i >= 4 {
			t["transaction_id"] = fmt.Sprintf("%s_tx_%d", account, i-1)
			t["name"] = []string{"Settlement", "Processing fee", "Refund"}[i-4]
			t["amount"] = []float64{-120, 3.60, 120}[i-4]
			t["date"] = fmt.Sprintf("2026-01-%02d", i)
			t["iso_currency_code"] = "USD"
			t["pending"] = false
		} else if kind != "removed" {
			t["name"] = []string{"Merchant charge", "Bank transfer"}[i%2]
			t["amount"] = []int{100, 50, 120}[i]
			t["date"] = "2026-01-01"
			t["iso_currency_code"] = "USD"
			t["pending"] = false
		}
		out[kind] = append(out[kind].([]fields), t)
	}
	return out, nil
}
func (s *state) shop(p projectData, op string, in fields) (fields, error) {
	kind := strings.TrimPrefix(op, "list_")
	rows := []fields{}
	seen := map[string]bool{}
	query := textField(in, "query")
	add := func(id, name, stamp string, i int) {
		if seen[id] {
			return
		}
		seen[id] = true
		email := fixtureUser(p, i)["email"]
		customer := fields{"id": fmt.Sprintf("gid://shopify/Customer/%d", i+1), "email": email}
		money := fields{"amount": fmt.Sprintf("%d.00", 10*(i+1)), "currencyCode": "USD"}
		row := fields{"id": id, "updatedAt": stamp}
		switch kind {
		case "orders":
			row["name"] = name
			row["createdAt"] = stamp
			row["displayFinancialStatus"] = "PAID"
			row["displayFulfillmentStatus"] = "UNFULFILLED"
			row["totalPriceSet"] = fields{"shopMoney": money}
			row["customer"] = customer
			row["lineItems"] = fields{"nodes": []fields{{"quantity": p.quantity(), "product": fields{"id": fmt.Sprintf("gid://shopify/Product/%d", i+1)}, "variant": fields{"id": fmt.Sprintf("gid://shopify/ProductVariant/%d", i+1)}}}}
			if i == 0 && s.Clock >= projectEpoch+86400*5 {
				row["displayFinancialStatus"] = "REFUNDED"
				row["refunds"] = []fields{{"id": "gid://shopify/Refund/" + fingerprint(id), "totalRefundedSet": fields{"shopMoney": money}}}
			}
		case "products":
			row["title"] = name
			row["handle"] = p.Objects[i%len(p.Objects)].Key + "-" + strconv.Itoa(i+1)
			row["status"] = "ACTIVE"
			row["variants"] = fields{"nodes": []fields{{"id": fmt.Sprintf("gid://shopify/ProductVariant/%d", i+1), "sku": row["handle"], "price": money["amount"], "inventoryQuantity": 10 + i}}}
		case "customers":
			row["displayName"] = name
			row["email"] = email
			row["createdAt"] = stamp
			row["numberOfOrders"] = "1"
			row["amountSpent"] = money
		}
		if matches(name+" "+id+" "+fmt.Sprint(email), query) {
			rows = append(rows, row)
		}
	}
	if kind == "orders" {
		for i := len(s.Events) - 1; i >= 0; i-- {
			e := s.Events[i]
			var body fields
			if e.Type != "orders.create" || json.Unmarshal(e.Body, &body) != nil {
				continue
			}
			id := textField(body, "id")
			if !strings.HasPrefix(id, "gid://") {
				id = "gid://shopify/Order/" + id
			}
			name := textField(body, "name")
			if name == "" {
				name = p.label(0)
			}
			add(id, name, textField(body, "created_at"), 0)
		}
	}
	prefix := map[string]string{"products": "Product", "customers": "Customer", "orders": "Order"}[kind]
	for i := 0; i < p.count(); i++ {
		id := fmt.Sprintf("gid://shopify/%s/%d", prefix, i+1)
		if i == 0 && kind == "orders" && p.external != "" {
			id = "gid://shopify/Order/" + p.external
		}
		add(id, p.label(i), stampAt(projectEpoch), i)
	}
	page, next, e := pageRows(rows, in)
	return fields{"data": fields{kind: fields{"nodes": page, "pageInfo": fields{"hasNextPage": next != "", "endCursor": next}}}}, e
}

func (s *state) webinars(p projectData, op string, in fields) (fields, error) {
	meetings := []fields{}
	index := map[string]fields{}
	put := func(id, name, status string) {
		if old := index[id]; old != nil {
			old["status"] = status
			if name != "" {
				old["topic"] = name
			}
			return
		}
		if name == "" {
			name = p.label(0)
		}
		row := fields{"id": id, "topic": name, "status": status, "type": 5, "start_time": stampAt(projectEpoch), "host_id": p.Key}
		meetings = append(meetings, row)
		index[id] = row
	}
	for i := 0; i < p.count(); i++ {
		id := strconv.Itoa(100 + i)
		if i == 0 && p.external != "" {
			id = p.external
		}
		put(id, p.label(i), "waiting")
	}
	for _, e := range s.Events {
		var b fields
		if e.Type != "webinar.started" || json.Unmarshal(e.Body, &b) != nil {
			continue
		}
		obj := objectField(objectField(b, "payload"), "object")
		put(textField(obj, "id"), textField(obj, "topic"), "started")
	}
	id := textField(in, "webinar_id")
	if op != "list_webinars" && index[id] == nil {
		return nil, denied
	}
	if op == "get_webinar" {
		return index[id], nil
	}
	key := "webinars"
	if op == "list_registrants" {
		key = "registrants"
		meetings = []fields{}
		for i := 0; i < p.count(); i++ {
			u := fixtureUser(p, i)
			meetings = append(meetings, fields{"id": fmt.Sprintf("%s_%d", id, i+1), "first_name": u["firstname"], "last_name": u["lastname"], "email": u["email"], "status": "approved"})
		}
	}
	rows := []fields{}
	for _, m := range meetings {
		if status := textField(in, "status"); status == "" || m["status"] == status {
			rows = append(rows, m)
		}
	}
	page, next, e := pageRows(rows, in)
	return fields{key: page, "total_records": len(rows), "next_page_token": next, "page_size": num(in, "page_size", 100)}, e
}
