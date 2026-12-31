package development

import (
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"github.com/domainry/domainry-connectors/internal/shopify"
	"math"
	"strconv"
	"strings"
)

// Quotes are estimates for development, never carrier tariffs.
func rate(provider string, in fields) (fields, error) {
	var from, to, unit string
	var packages []any
	country := func(x fields, k, a, c string) string { return textField(objectField(objectField(x, k), a), c) }
	switch provider {
	case "dhl":
		from = country(in, "customerDetails", "shipperDetails", "countryCode")
		to = country(in, "customerDetails", "receiverDetails", "countryCode")
		packages, _ = in["packages"].([]any)
		unit = textField(in, "unitOfMeasurement")
	case "fedex":
		shipment := objectField(in, "requestedShipment")
		from = country(shipment, "shipper", "address", "countryCode")
		to = country(shipment, "recipient", "address", "countryCode")
		packages, _ = shipment["requestedPackageLineItems"].([]any)
	case "ups":
		shipment := objectField(objectField(in, "RateRequest"), "Shipment")
		from = country(shipment, "Shipper", "Address", "CountryCode")
		to = country(shipment, "ShipTo", "Address", "CountryCode")
		packages, _ = shipment["Package"].([]any)
		if x := objectField(shipment, "Package"); len(x) > 0 {
			packages = []any{x}
		}
	}
	valid := func(v string) bool { return len(v) == 2 && strings.Contains(" US GB CA DE FR JP CN AU SG ", " "+v+" ") }
	if !valid(from) || !valid(to) || len(packages) == 0 || len(packages) > 50 {
		return nil, denied
	}
	var kg float64
	for _, pkg := range packages {
		x, _ := pkg.(map[string]any)
		weight := x["weight"]
		switch provider {
		case "fedex":
			w := objectField(x, "weight")
			unit = textField(w, "units")
			weight = w["value"]
		case "ups":
			w := objectField(x, "PackageWeight")
			unit = textField(objectField(w, "UnitOfMeasurement"), "Code")
			weight = w["Weight"]
		}
		n, e := strconv.ParseFloat(fmt.Sprint(weight), 64)
		switch unit {
		case "metric", "KGS", "KG":
		case "imperial", "LB", "LBS":
			n *= 0.45359237
		default:
			return nil, denied
		}
		if e != nil || math.IsNaN(n) || n <= 0 || n > 70 {
			return nil, denied
		}
		kg += n
	}
	cost := 5 + math.Ceil(kg*2)*1.25
	if from != to {
		cost += 12
	}
	switch provider {
	case "dhl":
		return fields{"products": []fields{{"productCode": "P", "totalPrice": []fields{{"priceCurrency": "USD", "price": cost}}}}}, nil
	case "fedex":
		return fields{"output": fields{"rateReplyDetails": []fields{{"serviceType": "INTERNATIONAL_PRIORITY", "ratedShipmentDetails": []fields{{"currency": "USD", "totalNetCharge": cost}}}}}}, nil
	default:
		return fields{"RateResponse": fields{"RatedShipment": []fields{{"Service": fields{"Code": "07"}, "TotalCharges": fields{"CurrencyCode": "USD", "MonetaryValue": fmt.Sprintf("%.2f", cost)}}}}}, nil
	}
}

func (p projectData) quantity() int64 {
	if p.facts.Fields["quantity"] == nil {
		return 1
	}
	n, _ := strconv.ParseInt(fmt.Sprint(p.facts.Fields["quantity"]), 10, 32)
	return n
}
func (s *state) fulfillmentOrder(p projectData, in fields) (fields, error) {
	order := shopify.GID("Order", textField(in, "order_id"))
	if p.external == "" || textField(in, "cursor") != "" || p.order == "" || order != "gid://shopify/Order/"+p.order || p.quantity() < 1 {
		return nil, denied
	}
	id := "gid://shopify/FulfillmentOrder/" + p.external
	line := "gid://shopify/FulfillmentOrderLineItem/" + p.external
	left := p.quantity()
	for _, f := range s.Flows {
		if f.Parent == id && f.Status == "SUCCESS" {
			left -= f.Amount
		}
	}
	if left < 0 {
		return nil, denied
	}
	status := "OPEN"
	if left == 0 {
		status = "CLOSED"
	}
	row := fields{"id": id, "status": status, "lineItems": fields{"nodes": []fields{{"id": line, "totalQuantity": p.quantity(), "remainingQuantity": left}}}}
	s.collection("remaining")[id] = fields{"quantity": left, "line": line}
	return fields{"data": fields{"order": fields{"id": order, "fulfillmentOrders": fields{"nodes": []fields{row}, "pageInfo": fields{"hasNextPage": false, "endCursor": nil}}}}}, nil
}

func (s *state) shipment(p projectData, r sdk.CallRequest) (any, error) {
	in, e := readInput(r.Payload)
	if e != nil {
		return nil, e
	}
	id := "gid://shopify/FulfillmentOrder/" + p.external
	if p.order == "" || p.external == "" {
		return nil, denied
	}
	if r.OperationKey != "create_fulfillment" {
		f := s.Flows[shopify.GID("Fulfillment", textField(in, "fulfillment_id"))]
		if f == nil || f.Parent != id {
			return nil, denied
		}
		return s.executeFlow(r)
	}
	groups, _ := objectField(in, "input")["lineItemsByFulfillmentOrder"].([]any)
	if len(groups) != 1 {
		return nil, denied
	}
	group, _ := groups[0].(map[string]any)
	if textField(group, "fulfillmentOrderId") != id {
		return nil, denied
	}
	lines, _ := group["fulfillmentOrderLineItems"].([]any)
	if len(lines) != 1 {
		return nil, denied
	}
	line, _ := lines[0].(map[string]any)
	qty := minor(line, "quantity")
	if s.collection("remaining")[id] == nil {
		return nil, denied
	}
	if _, e = s.fulfillmentOrder(p, fields{"order_id": "gid://shopify/Order/" + p.order}); e != nil {
		return nil, e
	}
	remaining := s.collection("remaining")[id]
	if qty == 0 || qty > remaining["quantity"].(int64) || line["id"] != remaining["line"] {
		return nil, denied
	}
	out, e := s.executeFlow(r)
	if e != nil {
		return nil, e
	}
	f := s.Flows[textField(objectField(objectField(objectField(out, "data"), "fulfillmentCreate"), "fulfillment"), "id")]
	f.Parent = id
	f.Amount = qty
	return out, nil
}

var quoteEndpoints = map[string]string{
	"logistics/ups":   "/api/rating/v2409/Rate",
	"logistics/dhl":   "/rates",
	"logistics/fedex": "/rate/v1/rates/quotes",
}

func logisticsRead(pair, op string) bool {
	return op == "quote_rates" && quoteEndpoints[pair] != "" || pair == "logistics/shopify_fulfillment" && op == "list_fulfillment_orders"
}

// The provider has already converted the public input into a native request.
// Process only the declared read operation and return a provider envelope.
func (w *wire) logisticsRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	in, e := readInput(r.Body)
	if e != nil || r.Method != "POST" {
		return sdk.HTTPResponse{}, denied
	}
	var result fields
	if w.op == "quote_rates" {
		if r.URL != origin+quoteEndpoints[w.state.Pair] {
			return sdk.HTTPResponse{}, denied
		}
		result, e = rate(strings.TrimPrefix(w.state.Pair, "logistics/"), in)
	} else {
		if r.URL != shopify.Endpoint(shopify.Config{ShopDomain: "127.0.0.1"}) || !strings.HasPrefix(textField(in, "query"), "query FulfillmentOrders(") {
			return sdk.HTTPResponse{}, denied
		}
		params := objectField(in, "variables")
		result, e = w.state.fulfillmentOrder(w.project, fields{"order_id": params["id"], "cursor": params["after"]})
	}
	w.observed = true
	if e != nil {
		return reply(400, fields{})
	}
	return reply(200, result)
}
