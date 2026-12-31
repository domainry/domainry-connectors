package development

import (
	"encoding/json"
	"fmt"
	sdk "github.com/domainry/domainry-connector-sdk"
	"strings"
	"testing"
)

func TestPartialShipment(t *testing.T) {
	s := state{Pair: "logistics/shopify_fulfillment"}
	s.initialize("store")
	p := projectData{order: "12", external: "35", facts: sdk.DevelopmentProjection{Fields: fields{"quantity": float64(7)}}}
	remaining := func(want int) {
		t.Helper()
		result, e := s.fulfillmentOrder(p, fields{"order_id": "12"})
		raw, _ := json.Marshal(result)
		if e != nil || !strings.Contains(string(raw), fmt.Sprintf(`"remainingQuantity":%d`, want)) || !strings.Contains(string(raw), `"hasNextPage":false`) {
			t.Fatal(string(raw), e)
		}
	}
	run := func(op, payload string, ok bool) string {
		t.Helper()
		out, err := s.shipment(p, sdk.CallRequest{ConnectorKey: "logistics", ProviderKey: "shopify_fulfillment", OperationKey: op, Payload: []byte(payload)})
		if (err == nil) != ok {
			t.Fatal(op, err, out)
		}
		raw, _ := json.Marshal(out)
		return string(raw)
	}
	create := func(q int, ok bool) string {
		return run("create_fulfillment", fmt.Sprintf(`{"input":{"lineItemsByFulfillmentOrder":[{"fulfillmentOrderId":"gid://shopify/FulfillmentOrder/35","fulfillmentOrderLineItems":[{"id":"gid://shopify/FulfillmentOrderLineItem/35","quantity":%d}]}],"trackingInfo":{"number":"SE-1"}}}`, q), ok)
	}
	if _, e := s.fulfillmentOrder(p, fields{"order_id": "13"}); e == nil {
		t.Fatal("foreign order")
	}
	if _, e := s.fulfillmentOrder(p, fields{"order_id": "12", "cursor": "other"}); e == nil {
		t.Fatal("foreign cursor")
	}
	create(2, false)
	remaining(7)
	if !strings.Contains(create(2, true), "SE-1") {
		t.Fatal("lost tracking")
	}
	remaining(5)
	create(6, false)
	remaining(5)
	const update = `{"fulfillment_id":"1","input":{"number":"SE-2"}}`
	const cancel = `{"fulfillment_id":"1"}`
	p.external = "36"
	run("cancel_fulfillment", cancel, false)
	run("update_fulfillment_tracking", update, false)
	create(1, false)
	p.external = "35"
	if !strings.Contains(run("update_fulfillment_tracking", update, true), "SE-2") {
		t.Fatal("lost update")
	}
	create(5, true)
	remaining(0)
	run("cancel_fulfillment", cancel, true)
	run("cancel_fulfillment", cancel, false)
	run("update_fulfillment_tracking", update, false)
	remaining(2)
}

func TestCarrierQuoteInputs(t *testing.T) {
	for _, tc := range []struct{ provider, payload, metric, imperial, service string }{
		{"dhl", `{"customerDetails":{"shipperDetails":{"countryCode":"CN"},"receiverDetails":{"countryCode":"US"}},"packages":[{"weight":WEIGHT}],"unitOfMeasurement":"UNIT"}`, "metric", "imperial", "productCode"},
		{"fedex", `{"requestedShipment":{"shipper":{"address":{"countryCode":"CN"}},"recipient":{"address":{"countryCode":"US"}},"requestedPackageLineItems":[{"weight":{"value":WEIGHT,"units":"UNIT"}}]}}`, "KG", "LB", "INTERNATIONAL_PRIORITY"},
		{"ups", `{"RateRequest":{"Shipment":{"Shipper":{"Address":{"CountryCode":"CN"}},"ShipTo":{"Address":{"CountryCode":"US"}},"Package":{"PackageWeight":{"Weight":"WEIGHT","UnitOfMeasurement":{"Code":"UNIT"}}}}}}`, "KGS", "LBS", "07"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			quote := func(unit, weight, dest, price string) {
				t.Helper()
				raw := strings.NewReplacer("UNIT", unit, "WEIGHT", weight, "US", dest).Replace(tc.payload)
				in, e := readInput([]byte(raw))
				if e != nil {
					t.Fatal(e)
				}
				out, e := rate(tc.provider, in)
				if price == "" {
					if e == nil {
						t.Fatal(out)
					}
					return
				}
				result, _ := json.Marshal(out)
				for _, part := range []string{price, "USD", tc.service} {
					if e != nil || !strings.Contains(string(result), part) {
						t.Fatal(string(result), e)
					}
				}
			}
			quote(tc.metric, "2.5", "US", "23.25")
			quote(tc.imperial, "5.5", "US", "23.25")
			quote(tc.metric, "5", "US", "29.5")
			quote(tc.metric, "5", "ZZ", "")
			quote(tc.metric, "0", "US", "")
			quote("bad", "2", "US", "")
		})
	}
}
