package development

import (
	"encoding/json"
	"fmt"
	"github.com/domainry/domainry-connectors/internal/shopify"
	"maps"
	"slices"
	"strconv"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

// Persist only operational references and amounts. Documents, personal
// identity evidence and signing credentials never enter the scenario.
type flow struct {
	Expires   int64  `json:"expires,omitempty"`
	Parent    string `json:"parent,omitempty"`
	ID        string `json:"id"`
	Object    string `json:"object"`
	Status    string `json:"status"`
	Reference string `json:"reference,omitempty"`
	Amount    int64  `json:"amount,omitempty"`
	Refunded  int64  `json:"refunded,omitempty"`
	Changed   int64  `json:"changed"`
}

func lifecycle(pair, op string) bool {
	switch pair {
	case "payment/alipay", "payment/wechat_pay":
		return slices.Contains([]string{"create_native_payment_order", "close_payment_order", "close_payment_order_now", "query_payment_order", "create_payment_refund", "query_payment_refund"}, op)
	case "kyc_risk/persona":
		return op == "get_inquiry" || op == "create_inquiry"
	case "esign/docusign", "esign/signnow", "esign/fadada", "esign/adobe_sign":
		return slices.Contains([]string{"create_envelope", "get_envelope", "send_envelope", "void_envelope", "create_recipient_view", "list_envelope_status_changes"}, op)
	case "logistics/sf_express", "logistics/ups", "logistics/fedex", "logistics/dhl":
		return slices.Contains([]string{"track_shipment", "create_shipment", "create_shipment_operation", "create_pickup", "update_pickup", "cancel_pickup"}, op)
	case "logistics/shopify_fulfillment":
		return slices.Contains([]string{"create_fulfillment", "update_fulfillment_tracking", "cancel_fulfillment"}, op)
	}
	return false
}

func (s *state) newFlow(id, kind, status string) *flow {
	if s.Flows == nil {
		s.Flows = map[string]*flow{}
	}
	f := &flow{ID: id, Object: kind, Status: status, Changed: s.Clock}
	s.Flows[id] = f
	return f
}
func (s *state) move(id, action string) error {
	f := s.Flows[id]
	if f == nil {
		return denied
	}
	var success, failure, cancel string
	switch f.Object + "/" + f.Status {
	case "order/wait_buyer_pay":
		success, cancel = "trade_success", "trade_closed"
	case "order/notpay":
		success, failure, cancel = "success", "payerror", "closed"
	case "inquiry/created":
		success, failure = "approved", "declined"
	case "envelope/sent":
		success, failure, cancel = "completed", "declined", "voided"
	case "shipment/created":
		success, failure = "in_transit", "exception"
	case "shipment/in_transit":
		success, failure = "delivered", "exception"
	case "shipment/exception":
		success = "in_transit"
	default:
		return denied
	}
	next := map[string]string{"succeed": success, "fail": failure, "cancel": cancel}[action]
	if next == "" {
		return denied
	}
	f.Status = next
	if f.Object == "order" {
		s.paymentNotification(f)
	}
	f.Changed = s.Clock
	return s.workflowEvent(f)
}
func (s *state) executeFlow(r sdk.CallRequest) (fields, error) { return s.executeScopedFlow(r, "") }
func (s *state) executeScopedFlow(r sdk.CallRequest, parent string) (fields, error) {
	in, err := readInput(r.Payload)
	if err != nil {
		return nil, err
	}
	switch r.ConnectorKey {
	case "payment":
		return s.wallet(r.OperationKey, in)
	case "esign":
		return s.envelope(r.ProviderKey, r.OperationKey, in, parent)
	case "logistics":
		return s.ship(r.ProviderKey, r.OperationKey, in)
	case "kyc_risk":
		f := s.Flows[textField(in, "inquiry_id")]
		if r.OperationKey == "create_inquiry" {
			if textField(in, "inquiry_template_id") == "" && parent == "" {
				return nil, denied
			}
			f = s.newFlow(s.id("inq"), "inquiry", "created")
			f.Parent = parent
			f.Reference = textField(in, "reference-id")
		}
		if f == nil || f.Parent != parent || f.Object != "inquiry" {
			return nil, denied
		}
		return fields{"data": fields{"type": "inquiry", "id": f.ID, "attributes": fields{"status": f.Status, "reference-id": f.Reference}}}, nil
	}
	return nil, denied
}
func minor(in fields, k string) int64 {
	n, ok := in[k].(json.Number)
	if !ok {
		return 0
	}
	v, e := n.Int64()
	if e != nil || v <= 0 {
		return 0
	}
	return v
}
func (s *state) wallet(op string, in fields) (fields, error) {
	id := textField(in, "merchant_order_no")
	ref := textField(in, "merchant_refund_no")
	ali := s.Pair == "payment/alipay"
	if cur := textField(in, "currency"); cur != "" && cur != "CNY" {
		return nil, denied
	}
	f := s.Flows[id]
	if op == "query_payment_refund" {
		row := s.collection("refunds")[ref]
		if row == nil || ((ali || id != "") && row["merchant_order_no"] != id) {
			return nil, denied
		}
		return row, nil
	}
	if id == "" || len(id) > 64 {
		return nil, denied
	}
	if op == "create_native_payment_order" {
		amount := minor(in, "amount_minor")
		if f != nil || amount == 0 || textField(in, "subject") == "" {
			return nil, denied
		}
		var expires int64
		if raw := textField(in, "expires_at"); raw != "" {
			at, err := time.Parse(time.RFC3339, raw)
			if err != nil || at.Unix() <= s.Clock {
				return nil, denied
			}
			expires = at.Unix()
		}
		status := "notpay"
		if ali {
			status = "wait_buyer_pay"
		}
		f = s.newFlow(id, "order", status)
		f.Expires = expires
		f.Amount = amount
		f.Reference = s.id("txn")
	}
	if f == nil {
		return nil, denied
	}
	switch op {
	case "close_payment_order", "close_payment_order_now":
		if err := s.move(id, "cancel"); err != nil {
			return nil, err
		}
	case "create_payment_refund":
		amount := minor(in, "refund_amount_minor")
		refunds := s.collection("refunds")
		if (f.Status != "trade_success" && f.Status != "success") || amount == 0 || minor(in, "total_amount_minor") != f.Amount || amount > f.Amount-f.Refunded || ref == "" || refunds[ref] != nil {
			return nil, denied
		}
		f.Refunded += amount
		row := fields{"merchant_order_no": id, "merchant_refund_no": ref, "currency": "CNY", "status": "success", "amount_minor": f.Amount}
		if ali {
			row["refund_amount_minor"] = amount
			row["status"] = "refund_success"
			row["provider_order_no"] = f.Reference
		} else {
			row["provider_refund_no"] = s.id("refund")
		}
		refunds[ref] = row
		return row, nil
	}
	return fields{"merchant_order_no": id, "status": f.Status, "amount_minor": f.Amount, "currency": "CNY", "provider_order_no": f.Reference}, nil
}
func (s *state) envelope(provider, op string, in fields, parent string) (fields, error) {
	render := func(f *flow) fields {
		switch provider {
		case "adobe_sign":
			statuses := map[string]string{"draft": "DRAFT", "sent": "OUT_FOR_SIGNATURE", "completed": "SIGNED", "voided": "CANCELLED", "declined": "CANCELLED"}
			return fields{"id": f.ID, "status": statuses[f.Status]}
		case "fadada":
			return fields{"code": "100000", "data": fields{"signTaskId": f.ID, "signTaskStatus": f.Status}}
		case "signnow":
			return fields{"id": f.ID, "status": f.Status}
		default:
			return fields{"envelopeId": f.ID, "status": f.Status}
		}
	}
	id := textField(in, "envelope_id")
	f := s.Flows[id]
	if f != nil && (f.Parent != parent || f.Object != "envelope") {
		return nil, denied
	}
	input := objectField(in, "input")
	switch op {
	case "list_envelope_status_changes":
		if textField(in, "cursor") != "" || textField(in, "query") != "" {
			return nil, denied
		}
		var from time.Time
		if provider == "docusign" {
			v, err := time.Parse(time.RFC3339, textField(in, "from_date"))
			if err != nil {
				return nil, denied
			}
			from = v
		}
		items := []fields{}
		for _, id := range slices.Sorted(maps.Keys(s.Flows)) {
			f := s.Flows[id]
			if f.Parent == parent && f.Object == "envelope" && !time.Unix(f.Changed, 0).Before(from) {
				items = append(items, render(f))
			}
		}
		if provider == "adobe_sign" {
			return fields{"userAgreementList": items}, nil
		}
		return fields{"envelopes": items, "resultSetSize": strconv.Itoa(len(items))}, nil
	case "create_envelope":
		if len(input) == 0 {
			return nil, denied
		}
		status := "draft"
		if input["status"] == "sent" || input["state"] == "IN_PROCESS" {
			status = "sent"
		}
		f = s.newFlow(s.id("env"), "envelope", status)
		f.Parent = parent
	case "send_envelope":
		if provider == "signnow" && id != "" && len(input) > 0 && f == nil {
			f = s.newFlow(id, "envelope", "draft")
			f.Parent = parent
		}
		if f == nil || f.Status != "draft" {
			return nil, denied
		}
		f.Status = "sent"
		f.Changed = s.Clock
	case "void_envelope":
		if f == nil || (f.Status != "draft" && f.Status != "sent") || textField(in, "reason") == "" {
			return nil, denied
		}
		f.Status = "voided"
		f.Changed = s.Clock
	case "create_recipient_view":
		if f == nil || f.Status != "sent" || provider != "adobe_sign" && len(input) == 0 {
			return nil, denied
		}
		link := "#development/" + fingerprint(f.ID)
		switch provider {
		case "adobe_sign":
			return fields{"signingUrlSetInfos": []fields{{"signingUrls": []fields{{"esignUrl": link}}}}}, nil
		case "fadada":
			return fields{"code": "100000", "data": fields{"actorSignTaskUrl": link, "signTaskId": id}}, nil
		case "signnow":
			return fields{"data": fields{"link": link}}, nil
		default:
			return fields{"url": link}, nil
		}
	}
	if f == nil {
		return nil, denied
	}
	return render(f), nil
}

func (s *state) ship(provider, op string, in fields) (fields, error) {
	input := objectField(in, "input")
	if provider == "shopify_fulfillment" {
		key := map[string]string{"create_fulfillment": "fulfillmentCreate", "update_fulfillment_tracking": "fulfillmentTrackingInfoUpdate", "cancel_fulfillment": "fulfillmentCancel"}[op]
		f := s.Flows[shopify.GID("Fulfillment", textField(in, "fulfillment_id"))]
		if op == "create_fulfillment" {
			if len(input) == 0 {
				return nil, denied
			}
			s.Sequence++
			f = s.newFlow(fmt.Sprintf("gid://shopify/Fulfillment/%d", s.Sequence), "fulfillment", "SUCCESS")
		} else if f == nil || f.Status != "SUCCESS" {
			return nil, denied
		}
		if op == "cancel_fulfillment" {
			f.Status = "CANCELLED"
		} else {
			if op == "update_fulfillment_tracking" && len(input) == 0 {
				return nil, denied
			}
			if op == "create_fulfillment" {
				input = objectField(input, "trackingInfo")
			}
			f.Reference = textField(input, "number")
		}
		row := fields{"id": f.ID, "status": f.Status}
		if f.Reference != "" && op != "cancel_fulfillment" {
			row["trackingInfo"] = []fields{{"number": f.Reference}}
		}
		return fields{"data": fields{key: fields{"fulfillment": row, "userErrors": []any{}}}}, nil
	}
	switch op {
	case "create_pickup", "update_pickup", "cancel_pickup":
		f := s.Flows[textField(in, "pickup_id")]
		if op != "cancel_pickup" && len(input) == 0 {
			return nil, denied
		}
		if op == "create_pickup" {
			f = s.newFlow(s.id("pickup"), "pickup", "scheduled")
		}
		if f == nil || f.Object != "pickup" || f.Status != "scheduled" {
			return nil, denied
		}
		if op == "cancel_pickup" {
			f.Status = "cancelled"
		} else {
			raw, _ := json.Marshal(input)
			f.Reference = fingerprint(string(raw))
		}
		if provider == "fedex" {
			return fields{"output": fields{"pickupConfirmationCode": f.ID}}, nil
		}
		return fields{"dispatchConfirmationNumber": f.ID}, nil
	case "create_shipment", "create_shipment_operation":
		if len(input) == 0 {
			return nil, denied
		}
		id := s.id("shipment")
		s.newFlow(id, "shipment", "created")
		switch provider {
		case "ups":
			return fields{"ShipmentResponse": fields{"ShipmentResults": fields{"ShipmentIdentificationNumber": id}}}, nil
		case "fedex":
			return fields{"output": fields{"transactionShipments": []fields{{"masterTrackingNumber": id}}}}, nil
		default:
			return fields{"shipmentTrackingNumber": id}, nil
		}
	case "track_shipment":
		id := textField(in, "tracking_number")
		f := s.Flows[id]
		if f == nil || f.Object != "shipment" {
			return nil, denied
		}
		switch provider {
		case "ups":
			return fields{"trackResponse": fields{"shipment": []fields{{"package": []fields{{"trackingNumber": id, "currentStatus": fields{"description": f.Status}}}}}}}, nil
		case "fedex":
			return fields{"output": fields{"completeTrackResults": []fields{{"trackingNumber": id, "trackResults": []fields{{"latestStatusDetail": fields{"description": f.Status}}}}}}}, nil
		case "sf_express":
			return fields{"shipments": []fields{{"mailNo": id, "routes": []fields{{"remark": f.Status}}}}}, nil
		default:
			return fields{"shipments": []fields{{"id": id, "status": fields{"status": f.Status}}}}, nil
		}
	}
	return nil, denied
}
