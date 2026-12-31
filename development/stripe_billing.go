package development

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var developmentAccount = regexp.MustCompile(`^acct_dev_[A-Za-z0-9_]{1,64}$`)

// Test methods are local aliases. Never accept a card number or bank token.
func (s *state) stripeBilling(op string, p *payment, path []string, f url.Values) (any, error) {
	book := s.book()
	customer := book.Records[f.Get("customer")]
	is := func(x *payment, kind string) bool { return x != nil && x.Object == kind }
	amount := func() int64 {
		n, e := strconv.ParseInt(f.Get("amount"), 10, 64)
		if e != nil || n < 1 || n > 99999999 {
			return 0
		}
		return n
	}
	switch op {
	case "update_customer":
		if !is(p, "customer") {
			return nil, denied
		}
		if f.Has("name") {
			p.Name = f.Get("name")
		}
		if f.Has("email") {
			p.Email = f.Get("email")
		}
		return p, nil
	case "attach_payment_method":
		if !is(customer, "customer") || len(path) != 3 || !strings.HasPrefix(path[1], "pm_dev_") || p != nil {
			return nil, denied
		}
		p = &payment{ID: path[1], Object: "payment_method", Customer: customer.ID}
		book.Records[p.ID] = p
		return p, nil
	case "detach_payment_method":
		if !is(p, "payment_method") || p.Customer == "" {
			return nil, denied
		}
		p.Customer = ""
		return p, nil
	case "process_card_payment":
		if amount() == 0 || !currencyCode.MatchString(f.Get("currency")) {
			return nil, denied
		}
		method := f.Get("payment_method")
		if method != "pm_dev_approved" && method != "pm_dev_declined" && method != "pm_dev_action" {
			return nil, denied
		}
		p = s.newPayment("pi", "payment_intent", "requires_payment_method")
		p.Amount = amount()
		p.Currency = f.Get("currency")
		if method == "pm_dev_action" {
			p.Status = "requires_action"
			s.emit("payment_intent.requires_action", p)
			return p, nil
		}
		outcome := "succeed"
		if method == "pm_dev_declined" {
			outcome = "fail"
		}
		return p, s.transition(p, outcome)
	case "capture_payment_intent":
		if !is(p, "payment_intent") || p.Status != "requires_capture" {
			return nil, denied
		}
		n := p.Amount
		if f.Has("amount_to_capture") {
			v, err := strconv.ParseInt(f.Get("amount_to_capture"), 10, 64)
			if err != nil || v < 1 || v > n {
				return nil, denied
			}
			n = v
		}
		p.Received = n
		p.Status = "succeeded"
		s.emit("payment_intent.succeeded", p)
		return p, nil
	case "create_invoice":
		if !is(customer, "customer") || f.Has("subscription") {
			return nil, denied
		}
		p = s.newPayment("in", "invoice", "draft")
		p.Customer = customer.ID
		s.emit("invoice.created", p)
		return p, nil
	case "create_invoice_item":
		inv := book.Records[f.Get("invoice")]
		if !is(customer, "customer") || amount() == 0 || !is(inv, "invoice") || inv.Status != "draft" || inv.Customer != customer.ID || !currencyCode.MatchString(f.Get("currency")) || inv.Currency != "" && inv.Currency != f.Get("currency") {
			return nil, denied
		}
		p = s.newPayment("ii", "invoiceitem", "")
		p.Currency = f.Get("currency")
		p.Amount = amount()
		p.Customer = customer.ID
		p.Invoice = inv.ID
		inv.Currency = p.Currency
		inv.DueAmount += p.Amount
		inv.TotalInvoice = inv.DueAmount
		return p, nil
	case "finalize_invoice", "pay_invoice", "void_invoice":
		if !is(p, "invoice") || p.Subscription != "" {
			return nil, denied
		}
		if op == "finalize_invoice" && p.Status == "draft" && p.DueAmount > 0 {
			p.Status = "open"
			s.emit("invoice.finalized", p)
			return p, nil
		}
		if p.Status != "open" {
			return nil, denied
		}
		if op == "pay_invoice" {
			p.PaidAmount = p.DueAmount
			p.Status = "paid"
			s.emit("invoice.paid", p)
			return p, nil
		}
		if op == "void_invoice" {
			p.Status = "void"
			s.emit("invoice.voided", p)
			return p, nil
		}
	case "create_payout":
		if amount() == 0 || !currencyCode.MatchString(f.Get("currency")) || f.Has("destination") {
			return nil, denied
		}
		p = s.newPayment("po", "payout", "pending")
		p.Amount = amount()
		p.Currency = f.Get("currency")
		s.emit("payout.created", p)
		return p, nil
	case "list_payouts", "list_disputes":
		if f.Has("starting_after") || f.Has("ending_before") || f.Has("destination") || f.Has("charge") {
			return nil, denied
		}
		kind := map[string]string{"list_payouts": "payout", "list_disputes": "dispute"}[op]
		rows := []*payment{}
		for _, v := range book.Records {
			if v.Object == kind && (!f.Has("status") || v.Status == f.Get("status")) && (!f.Has("payment_intent") || v.PaymentIntent == f.Get("payment_intent")) {
				rows = append(rows, v)
			}
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].ID > rows[j].ID })
		limit := 10
		if f.Has("limit") {
			limit, _ = strconv.Atoi(f.Get("limit"))
			if limit < 1 || limit > 100 {
				return nil, denied
			}
		}
		return fields{"object": "list", "data": rows[:min(limit, len(rows))], "has_more": len(rows) > limit}, nil
	case "update_dispute":
		if !is(p, "dispute") || p.Status != "needs_response" || len(f) == 0 {
			return nil, denied
		}
		if f.Get("submit") != "false" {
			p.Status = "under_review"
		}
		s.emit("charge.dispute.updated", p)
		return p, nil
	case "retrieve_connect_account", "create_connect_account_link":
		acct := f.Get("account")
		if op == "retrieve_connect_account" && len(path) == 2 {
			acct = path[1]
		}
		if !developmentAccount.MatchString(acct) {
			return nil, denied
		}
		account := book.Records[acct]
		if account == nil {
			account = &payment{Object: "account", ID: acct, Status: "restricted"}
			book.Records[acct] = account
		}
		if op == "retrieve_connect_account" {
			enabled := account.Status == "enabled"
			return fields{"id": acct, "object": "account", "charges_enabled": enabled, "payouts_enabled": enabled, "details_submitted": enabled || account.Status == "rejected"}, nil
		}
		if account.Status == "enabled" {
			return nil, denied
		}
		account.Status = "onboarding"
		return fields{"object": "account_link", "created": s.Clock, "expires_at": s.Clock + 300, "url": "https://capture.invalid/onboarding/" + url.PathEscape(acct)}, nil
	}
	return nil, denied
}
