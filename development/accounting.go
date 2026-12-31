package development

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	sdk "github.com/domainry/domainry-connector-sdk"
)

// The isolated book shares its chart between discovery and posting.
var chart = map[string][]fields{
	"Account": {{"Id": "101", "Name": "Cash", "Active": true}, {"Id": "102", "Name": "Receivables", "Active": true}},
	"TaxCode": {{"Id": "2", "Name": "Development exempt", "Active": true}},
}

// The two capture-only adapters have no chart API. They use the same
// development roles with their own provider-local identifiers.
func journalAccount(pair, id string) bool {
	switch pair {
	case "accounting/quickbooks":
		return chartContains("Account", id)
	case "accounting/freee", "accounting/money_forward":
		return id == "1" || id == "2"
	}
	return false
}
func chartContains(kind, id string) bool {
	for _, row := range chart[kind] {
		if row["Id"] == id {
			return true
		}
	}
	return false
}
func bookLimit(in fields) (int, error) {
	if in["limit"] == nil || fmt.Sprint(in["limit"]) == "0" {
		return 100, nil
	}
	n, e := strconv.Atoi(fmt.Sprint(in["limit"]))
	if e != nil || n < 1 || n > 1000 {
		return 0, denied
	}
	return n, nil
}
func bookList(kind string, rows []fields, in fields) (fields, error) {
	limit, e := bookLimit(in)
	if e != nil {
		return nil, e
	}
	if since := textField(in, "changed_since"); since != "" {
		at, e := time.Parse(time.RFC3339, since)
		if e != nil {
			return nil, denied
		}
		selected := []fields{}
		for _, row := range rows {
			stamp := time.Unix(projectEpoch, 0)
			if raw := textField(objectField(row, "MetaData"), "LastUpdatedTime"); raw != "" {
				stamp, e = time.Parse(time.RFC3339, raw)
				if e != nil {
					return nil, denied
				}
			}
			if !stamp.Before(at) {
				selected = append(selected, row)
			}
		}
		rows = selected
	}
	rows = rows[:min(limit, len(rows))]
	return fields{"QueryResponse": fields{kind: rows, "startPosition": 1, "maxResults": len(rows)}}, nil
}

// Calculate in integer hundredths, rejecting amounts outside this model.
const maxBookAmount int64 = 100000000000000

func bookAmount(value any) (int64, error) {
	var raw string
	switch v := value.(type) {
	case json.Number:
		raw = v.String()
	case float64:
		raw = strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return 0, denied
	}
	major, fraction, _ := strings.Cut(raw, ".")
	if strings.HasPrefix(major, "-") || len(fraction) > 2 {
		return 0, denied
	}
	n, e := strconv.ParseInt(major+fraction+strings.Repeat("0", 2-len(fraction)), 10, 64)
	if e != nil || n < 0 || n > maxBookAmount {
		return 0, denied
	}
	return n, nil
}
func bookNumber(n int64) json.Number { return json.Number(fmt.Sprintf("%d.%02d", n/100, n%100)) }
func prepareInvoice(row, old fields) error {
	lines, _ := row["Line"].([]any)
	if len(lines) == 0 || row["TxnTaxDetail"] != nil || row["Deposit"] != nil {
		return denied
	}
	var total, paid int64
	for _, v := range lines {
		line, _ := v.(fields)
		n, e := bookAmount(line["Amount"])
		if e != nil || n <= 0 || total > maxBookAmount-n {
			return denied
		}
		total += n
	}
	if old != nil {
		original, e := bookAmount(old["TotalAmt"])
		if e != nil {
			return e
		}
		balance, e := bookAmount(old["Balance"])
		if e != nil {
			return e
		}
		paid = original - balance
		if paid > total || paid < 0 || textField(objectField(row, "CustomerRef"), "value") != textField(objectField(old, "CustomerRef"), "value") {
			return denied
		}
	}
	row["TotalAmt"], row["Balance"] = bookNumber(total), bookNumber(total-paid)
	return nil
}
func (s *state) applyReceipt(in fields) error {
	amount, e := bookAmount(in["TotalAmt"])
	if e != nil || amount == 0 {
		return denied
	}
	lines, ok := in["Line"].([]any)
	if in["Line"] != nil && !ok {
		return denied
	}
	changes := map[string]fields{}
	for _, v := range lines {
		line, _ := v.(fields)
		links, _ := line["LinkedTxn"].([]any)
		n, e := bookAmount(line["Amount"])
		if e != nil || n == 0 || n > amount || len(links) != 1 {
			return denied
		}
		ref, _ := links[0].(fields)
		id := textField(ref, "TxnId")
		old := s.collection("Invoice")[id]
		if old == nil || changes[id] != nil || textField(ref, "TxnType") != "Invoice" ||
			textField(objectField(in, "CustomerRef"), "value") != textField(objectField(old, "CustomerRef"), "value") ||
			textField(objectField(in, "CurrencyRef"), "value") != textField(objectField(old, "CurrencyRef"), "value") {
			return denied
		}
		left, e := bookAmount(old["Balance"])
		if e != nil || left < n {
			return denied
		}
		token, e := strconv.Atoi(textField(old, "SyncToken"))
		if e != nil {
			return denied
		}
		row := maps.Clone(old)
		row["Balance"] = bookNumber(left - n)
		row["SyncToken"] = strconv.Itoa(token + 1)
		row["MetaData"] = fields{"LastUpdatedTime": stampAt(s.Clock)}
		changes[id] = row
		amount -= n
	}
	for id, row := range changes {
		s.collection("Invoice")[id] = row
	}
	in["UnappliedAmt"] = bookNumber(amount)
	return nil
}

// Recognize only the two statements generated by the account and tax-code
// operations. No arbitrary statement is evaluated.
var discoveryQuery = regexp.MustCompile(`^select \* from (Account|TaxCode)(?: where MetaData\.LastUpdatedTime >= '([^']+)')? maxresults ([0-9]+)$`)

func (w *wire) bookRequest(r sdk.HTTPRequest) (sdk.HTTPResponse, error) {
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme+"://"+u.Host != loopback || u.User != nil || u.Fragment != "" {
		return sdk.HTTPResponse{}, denied
	}
	if w.op == "create_journal_entry" {
		if r.Method != "POST" || u.Path != "/v3/company/local/journalentry" || w.journalKey == "" || w.source == "" || fingerprint(u.Query().Get("requestid")) != w.source {
			return sdk.HTTPResponse{}, denied
		}
		return w.postJournal(r.Body)
	}
	if r.Method != "GET" {
		return sdk.HTTPResponse{}, denied
	}
	q := u.Query()
	in := fields{}
	if w.op == "cdc_sync" {
		if u.Path != "/v3/company/local/cdc" {
			return sdk.HTTPResponse{}, denied
		}
		in["entities"], in["changed_since"] = q.Get("entities"), q.Get("changedSince")
	} else {
		kind := map[string]string{"list_accounts": "Account", "list_tax_codes": "TaxCode"}[w.op]
		parts := discoveryQuery.FindStringSubmatch(q.Get("query"))
		if u.Path != "/v3/company/local/query" || parts == nil || parts[1] != kind {
			return sdk.HTTPResponse{}, denied
		}
		in["changed_since"], in["limit"] = parts[2], json.Number(parts[3])
	}
	w.observed = true
	out, err := w.state.finance(w.op, in)
	if err != nil {
		return reply(400, fields{})
	}
	return reply(200, out)
}

// Only retain the monetary projection of the native POST. Free-form notes and
// descriptions must not leak through the development console or the CDC feed.
func (w *wire) postJournal(body []byte) (sdk.HTTPResponse, error) {
	s := w.state
	entries := s.collection("JournalEntry")
	receipts := s.collection("journalReceipts")
	if prior := receipts[w.source]; prior != nil {
		row := entries[textField(prior, "id")]
		if prior["digest"] != w.digest || row == nil {
			return sdk.HTTPResponse{}, denied
		}
		w.observed = true
		return reply(200, fields{"JournalEntry": row})
	}
	if w.duplicate != nil {
		return sdk.HTTPResponse{}, denied
	}
	in, err := readInput(body)
	if err != nil {
		return sdk.HTTPResponse{}, err
	}
	lines, _ := in["Line"].([]any)
	if len(lines) < 2 {
		return sdk.HTTPResponse{}, denied
	}
	for _, v := range lines {
		line, _ := v.(fields)
		delete(line, "Description")
		amount, e := strconv.ParseInt(fmt.Sprint(line["Amount"]), 10, 64)
		if e != nil || amount <= 0 || amount > 1<<53-1 {
			return sdk.HTTPResponse{}, denied
		}
	}
	id := strconv.FormatInt(w.captureSequence(), 10)
	if entries[id] != nil {
		return sdk.HTTPResponse{}, denied
	}
	s.Clock++
	row := fields{"Id": id, "SyncToken": "0", "TxnDate": in["TxnDate"], "Line": lines, "MetaData": fields{"LastUpdatedTime": stampAt(s.Clock)}}
	entries[id] = row
	receipts[w.source] = fields{"id": id, "digest": w.digest}
	w.record(fingerprint(w.journalKey), "", len(body))
	return reply(200, fields{"JournalEntry": row})
}
