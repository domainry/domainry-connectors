package development

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

const stripe = "payment/stripe"

var stripeOperations = map[string]bool{
	"update_customer": true, "attach_payment_method": true, "detach_payment_method": true, "capture_payment_intent": true, "process_card_payment": true,
	"create_invoice": true, "create_invoice_item": true, "finalize_invoice": true, "pay_invoice": true, "void_invoice": true,
	"create_payout": true, "list_payouts": true, "list_disputes": true, "update_dispute": true, "create_connect_account_link": true, "retrieve_connect_account": true,
	"create_checkout_session": true, "expire_checkout_session": true,
	"create_payment_intent": true, "confirm_payment_intent": true, "retrieve_payment_intent": true, "cancel_payment_intent": true,
	"create_refund": true, "list_refunds": true, "create_customer": true,
	"create_subscription": true, "cancel_subscription": true, "update_subscription": true,
}

type price struct {
	Amount    int64  `json:"amount"`
	Currency  string `json:"currency"`
	Recurring bool   `json:"recurring"`
}
type payment struct {
	LatestCharge  string `json:"latest_charge,omitempty"`
	Charge        string `json:"charge,omitempty"`
	Name          string `json:"name,omitempty"`
	Email         string `json:"email,omitempty"`
	Invoice       string `json:"invoice,omitempty"`
	TotalInvoice  int64  `json:"total,omitempty"`
	Received      int64  `json:"amount_received,omitempty"`
	ID            string `json:"id"`
	Object        string `json:"object"`
	Status        string `json:"status,omitempty"`
	Live          bool   `json:"livemode"`
	Amount        int64  `json:"amount,omitempty"`
	Currency      string `json:"currency,omitempty"`
	Customer      string `json:"customer,omitempty"`
	Price         string `json:"price,omitempty"`
	PaymentIntent string `json:"payment_intent,omitempty"`
	Subscription  string `json:"subscription,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Reference     string `json:"client_reference_id,omitempty"`
	URL           string `json:"url,omitempty"`
	Total         int64  `json:"amount_total,omitempty"`
	Paid          string `json:"payment_status,omitempty"`
	Refunded      int64  `json:"amount_refunded,omitempty"`
	PeriodEnd     int64  `json:"current_period_end,omitempty"`
	CancelAtEnd   bool   `json:"cancel_at_period_end,omitempty"`
	InvoiceID     string `json:"latest_invoice,omitempty"`
	PaidAmount    int64  `json:"amount_paid,omitempty"`
	DueAmount     int64  `json:"amount_due,omitempty"`
}
type ledger struct {
	BillingDays map[string]int      `json:"billing_days,omitempty"`
	Prices      map[string]price    `json:"prices"`
	Records     map[string]*payment `json:"records"`
}

func (s *state) book() *ledger {
	if s.Payments == nil {
		s.Payments = &ledger{Prices: map[string]price{}, Records: map[string]*payment{}}
	}
	return s.Payments
}
func (s *state) newPayment(prefix, kind, status string) *payment {
	p := &payment{ID: s.id(prefix), Object: kind, Status: status}
	s.book().Records[p.ID] = p
	return p
}

func (w *wire) stripeRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.Host != host || !strings.HasPrefix(u.Path, "/v1/") {
		return sdk.HTTPResponse{}, denied
	}
	input, err := url.ParseQuery(string(r.Body))
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	if r.Method == "GET" {
		input = u.Query()
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/v1/"), "/")
	for _, x := range parts {
		if x == "" || x == "." || x == ".." {
			return sdk.HTTPResponse{}, denied
		}
	}
	if w.op == "list_balance_transactions" && (u.Path != "/v1/balance_transactions" || r.Method != "GET") {
		return sdk.HTTPResponse{}, denied
	}
	result, err := w.state.stripeOperation(w.op, parts, input)
	if err != nil {
		return sdk.HTTPResponse{StatusCode: 400, Body: []byte(`{"error":{"code":"invalid_scenario_transition"}}`)}, nil
	}
	if p, ok := result.(*payment); ok && w.op == "create_checkout_session" && w.console != "" {
		p.URL = w.checkoutURL(p.ID, input.Get("success_url"))
	}
	w.observed = true
	raw, err := json.Marshal(result)
	return sdk.HTTPResponse{StatusCode: 200, Body: raw}, err
}

// Session IDs are deterministic inside a scenario. Scope the browser entry
// to the real invocation, even when different apps share a loopback origin.
func (w *wire) checkoutURL(id, success string) string {
	q := url.Values{"development": {w.key}, "checkout": {id}, "flow": {w.source}}
	// Do not rely on Referer, which can be absent or point at an older route.
	// Only carry a local application path. The console validates it again.
	u, err := url.Parse(success)
	if err == nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1") &&
		strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") &&
		!strings.ContainsAny(u.Path, "\\\r\n") && !strings.HasPrefix(u.Path, "/admin") {
		q.Set("return_to", u.RequestURI())
	}
	return w.console + "?" + q.Encode()
}

func (s *state) stripeOperation(op string, path []string, f url.Values) (any, error) {
	book := s.book()
	var p *payment
	if len(path) >= 2 {
		p = book.Records[path[1]]
	}
	switch op {
	case "list_balance_transactions":
		args := fields{}
		for k, v := range f {
			if len(v) != 1 {
				return nil, denied
			}
			if k == "limit" {
				args[k] = json.Number(v[0])
			} else {
				args[k] = v[0]
			}
		}
		return s.balance(args)
	case "create_customer":
		p = s.newPayment("cus", "customer", "")
		p.Name = f.Get("name")
		p.Email = f.Get("email")
		return p, nil
	case "create_payment_intent":
		n, err := strconv.ParseInt(f.Get("amount"), 10, 64)
		if err != nil || n < 1 || len(f.Get("currency")) != 3 {
			return nil, denied
		}
		p = s.newPayment("pi", "payment_intent", "requires_payment_method")
		p.Amount, p.Currency, p.Customer = n, f.Get("currency"), f.Get("customer")
		return p, nil
	case "retrieve_payment_intent", "confirm_payment_intent", "cancel_payment_intent":
		if p == nil || p.Object != "payment_intent" {
			return nil, denied
		}
		if op == "retrieve_payment_intent" {
			return p, nil
		}
		outcome := "succeed"
		if op == "cancel_payment_intent" {
			outcome = "cancel"
		} else if f.Get("payment_method") == "pm_declined" {
			outcome = "fail"
		}
		return p, s.transition(p, outcome)
	case "create_checkout_session":
		quantity, err := strconv.ParseInt(f.Get("line_items[0][quantity]"), 10, 64)
		k, mode := f.Get("line_items[0][price]"), f.Get("mode")
		item, ok := book.Prices[k]
		if !ok || err != nil || quantity < 1 || quantity > 10000 || mode != "payment" && mode != "subscription" || item.Recurring != (mode == "subscription") {
			return nil, denied
		}
		p = s.newPayment("cs_test", "checkout.session", "open")
		p.Paid, p.Mode, p.Reference, p.Customer = "unpaid", mode, f.Get("client_reference_id"), f.Get("customer")
		p.Price, p.Total, p.Currency = k, item.Amount*quantity, item.Currency
		p.URL = "#development/checkout/" + p.ID
		return p, nil
	case "expire_checkout_session":
		if len(path) != 4 {
			return nil, denied
		}
		p = book.Records[path[2]]
		if p == nil || p.Object != "checkout.session" {
			return nil, denied
		}
		return p, s.transition(p, "expire")
	case "create_refund":
		pi := book.Records[f.Get("payment_intent")]
		if pi == nil || pi.Object != "payment_intent" || pi.Status != "succeeded" {
			return nil, denied
		}
		n := pi.Received - pi.Refunded
		if f.Has("amount") {
			var err error
			n, err = strconv.ParseInt(f.Get("amount"), 10, 64)
			if err != nil {
				return nil, denied
			}
		}
		if n <= 0 || n > pi.Received-pi.Refunded {
			return nil, denied
		}
		pi.Refunded += n
		p = s.newPayment("re", "refund", "succeeded")
		p.PaymentIntent, p.Amount, p.Currency = pi.ID, n, pi.Currency
		p.Charge = pi.LatestCharge
		s.emit("refund.created", p)
		s.emit("charge.refunded", map[string]any{"object": "charge", "id": pi.LatestCharge, "amount": pi.Amount, "amount_refunded": pi.Refunded, "currency": pi.Currency, "payment_intent": pi.ID, "refunded": pi.Received == pi.Refunded})
		return p, nil
	case "list_refunds":
		if f.Has("charge") || f.Has("starting_after") || f.Has("ending_before") {
			return nil, denied
		}
		values := []*payment{}
		for _, x := range book.Records {
			if x.Object == "refund" && (!f.Has("payment_intent") || x.PaymentIntent == f.Get("payment_intent")) {
				values = append(values, x)
			}
		}
		sort.Slice(values, func(i, j int) bool { return values[i].ID > values[j].ID })
		limit := 10
		if f.Has("limit") {
			var err error
			limit, err = strconv.Atoi(f.Get("limit"))
			if err != nil || limit < 1 || limit > 100 {
				return nil, denied
			}
		}
		return map[string]any{"object": "list", "data": values[:min(limit, len(values))], "has_more": len(values) > limit}, nil
	case "create_subscription":
		k := f.Get("items[0][price]")
		item := book.Prices[k]
		if !item.Recurring || f.Has("trial_end") {
			return nil, denied
		}
		return s.subscribe(f.Get("customer"), k, item.Amount, item.Currency), nil
	case "update_subscription", "cancel_subscription":
		if p == nil || p.Object != "subscription" || p.Status == "canceled" {
			return nil, denied
		}
		if op == "cancel_subscription" {
			return p, s.transition(p, "cancel")
		}
		if len(f) != 1 || !f.Has("cancel_at_period_end") {
			return nil, denied
		}
		v, err := strconv.ParseBool(f.Get("cancel_at_period_end"))
		if err != nil {
			return nil, err
		}
		p.CancelAtEnd = v
		s.emit("customer.subscription.updated", p)
		return p, nil
	}
	return s.stripeBilling(op, p, path, f)
}

func (s *state) subscribe(customer, k string, n int64, currency string) *payment {
	p := s.newPayment("sub", "subscription", "incomplete")
	p.Price, p.Customer, p.Amount, p.Currency = k, customer, n, currency
	s.emit("customer.subscription.created", p)
	return p
}

func (s *state) transition(p *payment, action string) error {
	switch p.Object {
	case "account":
		if p.Status != "onboarding" || (action != "succeed" && action != "fail") {
			return denied
		}
		p.Status = "enabled"
		if action == "fail" {
			p.Status = "rejected"
		}
		return nil
	case "payout", "dispute":
		if action != "succeed" && action != "fail" {
			return denied
		}
		if p.Object == "payout" && p.Status == "pending" {
			p.Status = "paid"
			if action == "fail" {
				p.Status = "failed"
			}
			s.emit("payout."+p.Status, p)
			return nil
		}
		if p.Object == "dispute" && p.Status == "under_review" {
			p.Status = "won"
			if action == "fail" {
				p.Status = "lost"
			}
			s.emit("charge.dispute.closed", p)
			return nil
		}
		return denied
	case "payment_intent":
		if action == "dispute" && p.Status == "succeeded" && p.Refunded == 0 {
			for _, d := range s.book().Records {
				if d.Object == "dispute" && d.PaymentIntent == p.ID {
					return denied
				}
			}
			d := s.newPayment("dp", "dispute", "needs_response")
			d.PaymentIntent = p.ID
			d.Charge = p.LatestCharge
			d.Amount = p.Received
			d.Currency = p.Currency
			s.emit("charge.dispute.created", d)
			return nil
		}
		if p.Status != "requires_payment_method" && p.Status != "requires_action" && !(p.Status == "requires_capture" && action == "cancel") {
			return denied
		}
		switch action {
		case "authorize":
			p.Status = "requires_capture"
			s.emit("payment_intent.amount_capturable_updated", p)
		case "succeed":
			p.Received = p.Amount
			p.Status = "succeeded"
			s.emit("payment_intent.succeeded", p)
		case "fail":
			p.Status = "requires_payment_method"
			s.emit("payment_intent.payment_failed", p)
		case "cancel":
			p.Status = "canceled"
			s.emit("payment_intent.canceled", p)
		default:
			return denied
		}
	case "checkout.session":
		if p.Status != "open" {
			return denied
		}
		if action == "expire" {
			p.Status = "expired"
			s.emit("checkout.session.expired", p)
			return nil
		}
		if action != "succeed" && action != "fail" {
			return denied
		}
		if p.Mode == "payment" {
			pi := s.book().Records[p.PaymentIntent]
			if pi == nil {
				pi = s.newPayment("pi", "payment_intent", "requires_payment_method")
				pi.Amount, pi.Currency, pi.Customer = p.Total, p.Currency, p.Customer
				p.PaymentIntent = pi.ID
			}
			if err := s.transition(pi, action); err != nil {
				return err
			}
		} else {
			if p.Customer == "" {
				p.Customer = s.newPayment("cus", "customer", "").ID
			}
			sub := s.book().Records[p.Subscription]
			if sub == nil {
				sub = s.subscribe(p.Customer, p.Price, p.Total, p.Currency)
				p.Subscription = sub.ID
			}
			if err := s.transition(sub, action); err != nil {
				return err
			}
		}
		if action == "succeed" {
			p.Status, p.Paid = "complete", "paid"
			s.emit("checkout.session.completed", p)
		}
	case "subscription":
		if p.Status == "canceled" {
			return denied
		}
		if action == "cancel" || p.CancelAtEnd && p.PeriodEnd > 0 && s.Clock >= p.PeriodEnd {
			p.Status = "canceled"
			s.emit("customer.subscription.deleted", p)
			return nil
		}
		if action != "succeed" && action != "fail" || p.Status == "active" && s.Clock < p.PeriodEnd {
			return denied
		}
		inv := s.book().Records[p.InvoiceID]
		if inv == nil || inv.Status == "paid" {
			inv = s.newPayment("in", "invoice", "open")
			inv.Customer, inv.Subscription, inv.DueAmount, inv.Currency = p.Customer, p.ID, p.Amount, p.Currency
			p.InvoiceID = inv.ID
		}
		if action == "fail" {
			if p.Status == "active" {
				p.Status = "past_due"
			}
			s.emit("invoice.payment_failed", inv)
		} else {
			p.Status = "active"
			p.PeriodEnd = s.book().nextPeriod(p.ID, p.PeriodEnd, s.Clock)
			inv.Status, inv.PaidAmount, inv.PeriodEnd = "paid", inv.DueAmount, p.PeriodEnd
			s.emit("invoice.paid", inv)
		}
		s.emit("customer.subscription.updated", p)
	default:
		return fmt.Errorf("%w: object cannot transition", denied)
	}
	return nil
}

// A late retry settles its existing invoice. Keep the original monthly
// boundary and restore the anchor after shorter months.
func (b *ledger) nextPeriod(id string, end, now int64) int64 {
	if end == 0 {
		end = now
	}
	at := time.Unix(end, 0).UTC()
	if b.BillingDays == nil {
		b.BillingDays = map[string]int{}
	}
	if b.BillingDays[id] == 0 {
		b.BillingDays[id] = at.Day()
	}
	last := time.Date(at.Year(), at.Month()+2, 0, at.Hour(), at.Minute(), at.Second(), 0, time.UTC)
	return last.AddDate(0, 0, min(last.Day(), b.BillingDays[id])-last.Day()).Unix()
}
