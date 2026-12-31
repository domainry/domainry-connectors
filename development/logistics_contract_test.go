package development_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	sdk "github.com/domainry/domainry-connector-sdk"
	dev "github.com/domainry/domainry-connectors/development"
)

func TestNativeQuoteTransport(t *testing.T) {
	for _, tc := range []struct{ pair, format, unit, price, service string }{
		{"logistics/dhl", `{"customerDetails":{"shipperDetails":{"countryCode":"CN"},"receiverDetails":{"countryCode":"US"}},"packages":[{"weight":%s}],"unitOfMeasurement":"metric"}`, "priceCurrency", "price", "productCode"},
		{"logistics/ups", `{"RateRequest":{"Shipment":{"Shipper":{"Address":{"CountryCode":"CN"}},"ShipTo":{"Address":{"CountryCode":"US"}},"Package":{"PackageWeight":{"Weight":"%s","UnitOfMeasurement":{"Code":"KGS"}}}}}}`, "CurrencyCode", "MonetaryValue", "Service"},
		{"logistics/fedex", `{"requestedShipment":{"shipper":{"address":{"countryCode":"CN"}},"recipient":{"address":{"countryCode":"US"}},"requestedPackageLineItems":[{"weight":{"value":%s,"units":"KG"}}]}}`, "currency", "totalNetCharge", "serviceType"},
	} {
		t.Run(tc.pair, func(t *testing.T) {
			b := business{t: t, pair: tc.pair}
			input := func(weight string) string { return fmt.Sprintf(`{"input":`+tc.format+"}", weight) }
			for _, v := range []struct{ weight, price string }{{"2.5", "23.25"}, {"1.7", "22"}} {
				raw := b.run("quote_rates", input(v.weight), true)
				price := v.price
				if tc.pair == "logistics/ups" {
					if price == "22" {
						price = "22.00"
					}
					price = fmt.Sprintf("%q", price)
				}
				if !strings.Contains(raw, fmt.Sprintf(`"%s":%s`, tc.price, price)) || !strings.Contains(raw, fmt.Sprintf(`"%s":"USD"`, tc.unit)) || !strings.Contains(raw, tc.service) || b.run("quote_rates", input(v.weight), true) != raw {
					t.Fatal(raw)
				}
			}
			for _, bad := range []string{"{}", `{"input":{}}`, input("0"), input("-1"), strings.Replace(input("2"), "US", "ZZ", 1)} {
				b.run("quote_rates", bad, false)
			}
		})
	}
}
func TestNativeFulfillmentOrderBinding(t *testing.T) {
	const pair = "logistics/shopify_fulfillment"
	m := new(memory)
	adapter, err := dev.BindProject(constructors[pair], "", `{"demo":{"project":{"key":"orders","order_source":"shop","objects":[{"key":"parcel","name":"Parcel","fields":{"title":"text","quantity":"integer"}}]}}}`)(m)
	if err != nil {
		t.Fatal(err)
	}
	c := sdk.Connection{Key: "demo", TenantID: "north", ConnectorKey: "logistics", ProviderKey: "shopify_fulfillment", Config: map[string]any{"development_profile": "offline-v1"}}
	call := func(record string, n int, order, cursor string, ok bool) string {
		t.Helper()
		ctx, e := sdk.WithDevelopmentProjection(t.Context(), sdk.DevelopmentProjection{Object: "parcel", Record: record, Action: "parcel.list", Fields: map[string]any{"title": "Salt", "quantity": float64(n)}})
		if e != nil {
			t.Fatal(e)
		}
		for _, op := range adapter.Descriptor().Operations {
			if op.Key != "list_fulfillment_orders" {
				continue
			}
			before := bytes.Clone(m.data)
			out, err := m.checkedRead(t, ctx, adapter, sdk.CallRequest{Connection: c, ConnectorKey: c.ConnectorKey, ProviderKey: c.ProviderKey, Principal: sdk.Principal{TenantID: c.TenantID}, Mode: op.Mode, OperationKey: op.Key, ContractSHA256: op.ContractSHA256, RequestRef: "list-" + record, Payload: fmt.Appendf(nil, `{"order_id":%q,"cursor":%q}`, order, cursor)})
			if (err == nil) != ok || err != nil && !bytes.Equal(before, m.data) {
				t.Fatal(record, n, err, string(out.Payload))
			}
			if !ok {
				return ""
			}
			var payload struct {
				Data struct {
					Order struct {
						ID                string
						FulfillmentOrders struct {
							Nodes []struct {
								ID        string
								LineItems struct {
									Nodes []struct{ TotalQuantity, RemainingQuantity int }
								}
							}
						}
					}
				}
			}
			if json.Unmarshal(out.Payload, &payload) != nil || !strings.HasSuffix(payload.Data.Order.ID, "/"+order) || len(payload.Data.Order.FulfillmentOrders.Nodes) != 1 {
				t.Fatal(string(out.Payload))
			}
			node := payload.Data.Order.FulfillmentOrders.Nodes[0]
			if len(node.LineItems.Nodes) != 1 || node.LineItems.Nodes[0].TotalQuantity != n || node.LineItems.Nodes[0].RemainingQuantity != n || node.ID == "" {
				t.Fatal(node)
			}
			return node.ID
		}
		t.Fatal("missing operation")
		return ""
	}
	ref := func(record string) string {
		return (sdk.DevelopmentTarget{Tenant: c.TenantID, Connection: "shop", Object: "parcel", Record: record}).ExternalReference()
	}
	first := call("a", 6, ref("a"), "", true)
	if call("b", 2, ref("b"), "", true) == first {
		t.Fatal("shared order")
	}
	call("b", 2, ref("a"), "", false)
	call("a", 6, ref("a"), "foreign", false)
	call("a", 6, "", "", false)
	if call("a", 6, ref("a"), "", true) != first {
		t.Fatal("order identity changed")
	}
}
