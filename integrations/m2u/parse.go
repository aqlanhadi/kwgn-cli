package m2u

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Snapshot is what one capture says, per account.
type Snapshot struct {
	CapturedAt time.Time  `json:"captured_at"`
	Accounts   []*Account `json:"accounts"`
	Warnings   []string   `json:"warnings,omitempty"`
}

// Account is one account or card as Maybank2u listed it.
type Account struct {
	// Number is what the site shows: the digits of a deposit account
	// ("112233445500"), or a card masked to its last four
	// ("xxxx-xxxx-xxxx-1234").
	Number string `json:"number"`
	Last4  string `json:"last4"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // "deposit" | "card"
	// Balance in sen, in the issuer's sign: a deposit's current balance, a
	// card's outstanding (what is owed, positive). Nil when no balance was
	// seen this capture.
	Balance *int64 `json:"balance,omitempty"`
	// BalanceAsOf is when the site says the balance was taken (Malaysia time).
	BalanceAsOf string `json:"balance_as_of,omitempty"`
	// Cards only: the latest statement as the site describes it.
	StatementDate    string `json:"statement_date,omitempty"`
	StatementBalance *int64 `json:"statement_balance,omitempty"`

	Posted Listing `json:"posted"`
	Held   Listing `json:"held"` // card authorisations not yet posted
}

// Listing is one run of history pages, newest first.
type Listing struct {
	Seen  bool  `json:"seen"`
	Rows  []Row `json:"rows"`
	Pages int   `json:"pages"`
	// Complete: the last page said there was nothing older.
	Complete bool `json:"complete"`
	// From is the first day the listing is known to hold in full
	// (YYYY-MM-DD). When the listing is complete it is the start of the
	// window asked for; otherwise the day after the oldest row seen, since a
	// page can end partway through a day.
	From   string `json:"from,omitempty"`
	Newest string `json:"newest,omitempty"`
	Window int    `json:"window_days,omitempty"`
}

// Row is one transaction as listed.
type Row struct {
	Date        string `json:"date"`                   // transaction date, YYYY-MM-DD
	PostingDate string `json:"posting_date,omitempty"` // absent on pending rows
	Description string `json:"description"`            // upper case, whitespace collapsed
	// Amount in sen, in the issuer's sign (kwgn's convention): on a deposit a
	// debit is negative; on a card a purchase is positive. The site serves
	// both from the cash side, so card amounts are negated here.
	Amount int64 `json:"amount"`
	// Foreign is the row in the currency it was spent in, where the site
	// says; nil for ringgit. Amount stays what the bank charged in RM.
	Foreign *Foreign `json:"foreign,omitempty"`
}

// Foreign is an amount in another currency. Cards carry it in their own
// fields (posted rows label it "S$" / "US$", held rows "SGD"); the deposit side
// prints it in the description only: a cross-border QR ends "*IDR 200000.00",
// a debit card abroad starts "SGD15.75 ".
type Foreign struct {
	// Amount in hundredths of the currency, as the site prints every
	// currency to two places (IDR included), in the row's own sign.
	Amount int64 `json:"amount"`
	// Currency is the ISO 4217 code; a card label the parser can't map is
	// kept as shown, with a warning.
	Currency string `json:"currency"`
}

// Type is "debit" or "credit" in the issuer's terms.
func (r Row) Type(kind string) string {
	if (kind == "card") == (r.Amount > 0) {
		return "debit"
	}
	return "credit"
}

var myt = time.FixedZone("MYT", 8*3600)

// Parse reads a capture.
func Parse(c *Capture) *Snapshot {
	s := &Snapshot{CapturedAt: c.EndedAt}
	if s.CapturedAt.IsZero() && len(c.Exchanges) > 0 {
		s.CapturedAt = c.Exchanges[len(c.Exchanges)-1].At
	}
	byNum := map[string]*Account{}
	get := func(num, name, kind string) *Account {
		key := accountKey(num)
		a := byNum[key]
		if a == nil {
			a = &Account{Number: num, Last4: last4(num), Kind: kind}
			byNum[key] = a
			s.Accounts = append(s.Accounts, a)
		}
		if a.Name == "" {
			a.Name = name
		}
		return a
	}
	warn := func(f string, args ...any) { s.Warnings = append(s.Warnings, fmt.Sprintf(f, args...)) }

	// Accounts first, in the order seen, later captures overriding.
	for _, ex := range c.Exchanges {
		if ex.Endpoint != EndpointAccounts {
			continue
		}
		var d dashboard
		if err := json.Unmarshal(ex.Body, &d); err != nil {
			warn("an accounts response could not be read: %v", err)
			continue
		}
		for _, x := range d.AccSummary {
			kind := ""
			switch x.Type {
			case "S", "D":
				kind = "deposit"
			case "C":
				kind = "card"
			default:
				continue // debit cards (Z) are a channel of a deposit account
			}
			a := get(strings.TrimSpace(x.DisplayNumber), strings.TrimSpace(x.LongName), kind)
			if id := strings.TrimSpace(x.AccIDNum); id != "" && accountKey(id) != accountKey(a.Number) {
				byNum[accountKey(id)] = a
			}
			a.BalanceAsOf = asOf(x.PageData.LastUpdated)
			if kind == "deposit" {
				if v, ok := sen(x.PageData.PrimaryBalance.Value); ok {
					a.Balance = &v
				}
			} else {
				if v, ok := sen(x.PageData.Outstanding.Value); ok {
					a.Balance = &v
				}
				if v, ok := sen(x.PageData.StatementBalance.Value); ok {
					a.StatementBalance = &v
				}
				for _, p := range x.PanelData {
					if p.Label == "Statement date" {
						a.StatementDate = longDate(p.Value)
					}
				}
			}
		}
	}

	// History: group pages into listings, then follow each listing's chain
	// of cursors from its first page.
	type page struct {
		cursor, next string
		more         bool
		rows         []Row
		at           time.Time
	}
	type listing struct {
		acct   *Account
		held   bool
		window int
		pages  map[string]page // by the cursor that asked for it
	}
	listings := map[string]*listing{}
	var order []string
	for _, ex := range c.Exchanges {
		if ex.Endpoint != EndpointHistory {
			continue
		}
		p := ex.Params
		tt := p["transactionType"]
		if tt != "" && tt != "unsettledTransactions" {
			continue // a filtered view (M2U or debit-card only) is a subset
		}
		num := p["displayNumber"]
		if num == "" {
			num = p["accountNumber"]
		}
		kind := "deposit"
		if p["accountType"] == "C" || p["type"] == "C" {
			kind = "card"
		}
		if num == "" {
			warn("a history response did not say which account it was for")
			continue
		}
		a := get(num, p["FDName"], kind)
		var h history
		if err := json.Unmarshal(ex.Body, &h); err != nil || h.Transaction == nil {
			warn("a history response for %s had no rows field: Maybank may have changed it", a.Last4)
			continue
		}
		var window int
		fmt.Sscan(p["timeSpan"], &window)
		lk := fmt.Sprintf("%s|%s|%d", accountKey(num), tt, window)
		l := listings[lk]
		if l == nil {
			l = &listing{acct: a, held: tt != "", window: window, pages: map[string]page{}}
			listings[lk] = l
			order = append(order, lk)
		}
		pg := page{cursor: cursorKey(p["reqInfo[retrievalReference]"]), next: cursorKey(h.ReqInfo.RetrievalReference),
			more: h.ReqInfo.ShowMore.bool(), at: ex.At}
		for _, t := range h.Transaction {
			amt, ok := sen(t.Amount)
			if !ok || amt == 0 {
				warn("a row on %s had an amount that could not be read (%s)", a.Last4, string(t.Amount))
				continue
			}
			if kind == "card" {
				amt = -amt
			}
			desc := clean(t.Description)
			fx, w := foreignOf(t.ForeignAmount, t.ForeignAmountCurrency, desc, amt)
			if w != "" {
				warn("a row on %s (%s): %s", a.Last4, desc, w)
			}
			pg.rows = append(pg.rows, Row{
				Date: shortDate(t.TransactionDate), PostingDate: shortDate(t.PostingDate),
				Description: desc, Amount: amt, Foreign: fx,
			})
		}
		l.pages[pg.cursor] = pg // a page opened twice: the later one stands
	}

	for _, lk := range order {
		l := listings[lk]
		// The chain: the first page is the one asked for with an empty cursor.
		var chain []page
		seen := map[string]bool{}
		cur := ""
		for {
			pg, ok := l.pages[cur]
			if !ok || seen[cur] {
				break
			}
			seen[cur] = true
			chain = append(chain, pg)
			if !pg.more || pg.next == "" {
				break
			}
			cur = pg.next
		}
		if len(chain) == 0 {
			warn("history for %s was opened partway (no first page): open it from the top", l.acct.Last4)
			continue
		}
		var lst Listing
		lst.Seen, lst.Pages, lst.Window = true, len(chain), l.window
		last := chain[len(chain)-1]
		lst.Complete = !last.more
		for _, pg := range chain {
			lst.Rows = append(lst.Rows, pg.rows...)
		}
		oldest := ""
		for _, r := range lst.Rows {
			if oldest == "" || r.Date < oldest {
				oldest = r.Date
			}
			if r.Date > lst.Newest {
				lst.Newest = r.Date
			}
		}
		switch {
		case lst.Complete && l.window > 0:
			lst.From = chain[0].at.In(myt).AddDate(0, 0, -l.window).Format("2006-01-02")
		case lst.Complete && l.held:
			lst.From = "" // pending lists have no window; complete means all of them
		case oldest != "":
			t, _ := time.Parse("2006-01-02", oldest)
			lst.From = t.AddDate(0, 0, 1).Format("2006-01-02")
		}
		// Keep the listing that reaches furthest back.
		dst := &l.acct.Posted
		if l.held {
			dst = &l.acct.Held
		}
		if !dst.Seen || reachesFurther(lst, *dst) {
			*dst = lst
		}
	}
	sort.SliceStable(s.Accounts, func(i, j int) bool {
		if s.Accounts[i].Kind != s.Accounts[j].Kind {
			return s.Accounts[i].Kind == "deposit"
		}
		return false
	})
	return s
}

// reachesFurther: a's rows are known in full further back than b's. An empty
// From is "everything" on a complete listing and "nothing known" otherwise.
func reachesFurther(a, b Listing) bool {
	if a.From == "" {
		return a.Complete && !(b.From == "" && b.Complete)
	}
	if b.From == "" {
		return !b.Complete
	}
	return a.From < b.From || (a.From == b.From && a.Complete && !b.Complete)
}

// ── the site's shapes ──

type flexBool struct{ v bool }

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	f.v = s == "true"
	return nil
}
func (f flexBool) bool() bool { return f.v }

type history struct {
	ReqInfo struct {
		ShowMore           flexBool `json:"showMore"`
		RetrievalReference string   `json:"retrievalReference"`
	} `json:"reqInfo"`
	Transaction []struct {
		Amount                json.RawMessage `json:"amount"`
		TransactionDate       string          `json:"transactionDate"`
		PostingDate           string          `json:"postingDate"`
		Description           string          `json:"description"`
		ForeignAmount         json.RawMessage `json:"foreignAmount"`
		ForeignAmountCurrency json.RawMessage `json:"foreignAmountCurrency"`
	} `json:"transaction"`
}

type valueBox struct {
	Value json.RawMessage `json:"value"`
}

type dashboard struct {
	AccSummary []struct {
		LongName      string `json:"longName"`
		DisplayNumber string `json:"displayNumber"`
		AccIDNum      string `json:"accIDNum"`
		Type          string `json:"type"`
		PanelData     []struct {
			Label string `json:"label"`
			Value string `json:"value"`
		} `json:"panelData"`
		PageData struct {
			LastUpdated      string   `json:"lastUpdated"`
			PrimaryBalance   valueBox `json:"primaryBalance"`
			Outstanding      valueBox `json:"outstanding"`
			StatementBalance valueBox `json:"statementBalance"`
		} `json:"pageData"`
	} `json:"accSummary"`
}

// ── helpers ──

var spaces = regexp.MustCompile(`\s+`)

func clean(s string) string {
	return strings.ToUpper(strings.TrimSpace(spaces.ReplaceAllString(s, " ")))
}

// sen reads "RM1,061.95", "-26.5", 1061.95 or "-RM584.57" as sen.
func sen(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, false
	}
	s = strings.Trim(s, `"`)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "RM"), " ")
	s = strings.ReplaceAll(s, ",", "")
	if s == "" {
		return 0, false
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return 0, false
	}
	v := d.Shift(2)
	if !v.Equal(v.Truncate(0)) {
		return 0, false
	}
	n := v.IntPart()
	if neg {
		n = -n
	}
	return n, true
}

// rawText reads a JSON string (or a bare value) as text.
func rawText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	s = strings.TrimSpace(string(raw))
	if s == "null" {
		return ""
	}
	return strings.Trim(s, `"`)
}

// hundredths reads "-832700.0", 1.0, "1,104,000.00" or "-1.25E7" as hundredths.
// present is false for an empty field ("", "None", null); ok is false when a
// present value isn't a whole number of hundredths.
func hundredths(raw json.RawMessage) (v int64, present, ok bool) {
	s := strings.ReplaceAll(rawText(raw), ",", "")
	if s == "" || strings.EqualFold(s, "none") {
		return 0, false, false
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return 0, true, false
	}
	h := d.Shift(2)
	if !h.Equal(h.Truncate(0)) {
		return 0, true, false
	}
	return h.IntPart(), true, true
}

// currencySymbols maps the labels Maybank2u shows (HTML-escaped: "S&#36;")
// to ISO 4217 codes. "$" and "¥" are left out: each names more than one.
var currencySymbols = map[string]string{
	"S$": "SGD", "US$": "USD", "A$": "AUD", "AU$": "AUD", "HK$": "HKD", "NT$": "TWD", "NZ$": "NZD", "C$": "CAD",
	"CA$": "CAD", "RP": "IDR", "€": "EUR", "£": "GBP", "฿": "THB", "₩": "KRW", "₱": "PHP", "₫": "VND", "₹": "INR",
	"RM": "MYR",
}

var isoCode = regexp.MustCompile(`^[A-Z]{3}$`)

// currencyCode maps a site label to its ISO code, or "" when it can't.
func currencyCode(label string) string {
	l := strings.ToUpper(strings.TrimSpace(html.UnescapeString(label)))
	if c, ok := currencySymbols[l]; ok {
		return c
	}
	if isoCode.MatchString(l) {
		return l
	}
	return ""
}

// knownCurrencies gates the codes read out of a description, where three
// capitals followed by a number could be anything else.
var knownCurrencies = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`AED AUD BDT BHD BND CAD CHF CNY CZK DKK EGP EUR GBP HKD HUF IDR ILS INR ISK JOD JPY
		KHR KRW KWD LAK LKR MAD MMK MOP MVR MXN NOK NPR NZD OMR PHP PKR PLN QAR SAR SEK SGD THB TRY TWD USD VND ZAR`) {
		knownCurrencies[c] = true
	}
}

var (
	// "QR34875448 UNIQLO GRAND BATAM *IDR 200000.00", "…RESTAURANT P*SGD 12.50"
	fxSuffix = regexp.MustCompile(`\* ?([A-Z]{3}) ?([0-9][0-9,]*\.[0-9]{2})$`)
	// "SGD15.75 COGOLINKS*FIRST BOW* , SG"
	fxPrefix = regexp.MustCompile(`^([A-Z]{3}) ?([0-9][0-9,]*\.[0-9]{2}) `)
)

// foreignOf reads a row's amount in another currency: the card fields, or
// else the deposit side's description. The sign follows the RM amount. The
// warning is for something present but unreadable, never for ringgit.
func foreignOf(rawAmt, rawLabel json.RawMessage, desc string, amt int64) (*Foreign, string) {
	var v int64
	var cur, warning string
	h, present, ok := hundredths(rawAmt)
	switch {
	case present && !ok:
		return nil, fmt.Sprintf("its amount in another currency could not be read (%s)", string(rawAmt))
	case ok && h != 0:
		label := rawText(rawLabel)
		cur = currencyCode(label)
		if cur == "" {
			cur = strings.TrimSpace(html.UnescapeString(label))
			if cur == "" {
				return nil, fmt.Sprintf("an amount in another currency (%s) with no currency", string(rawAmt))
			}
			warning = fmt.Sprintf("a currency label the parser doesn't know (%q), kept as shown", cur)
		}
		v = h
	}
	if cur == "" {
		m := fxSuffix.FindStringSubmatch(desc)
		if m == nil {
			m = fxPrefix.FindStringSubmatch(desc)
		}
		if m == nil || !knownCurrencies[m[1]] {
			return nil, ""
		}
		h, _, ok := hundredths(json.RawMessage(strconv.Quote(m[2])))
		if !ok || h == 0 {
			return nil, ""
		}
		cur, v = m[1], h
	}
	if cur == "MYR" {
		return nil, warning
	}
	if v < 0 {
		v = -v
	}
	if amt < 0 {
		v = -v
	}
	return &Foreign{Amount: v, Currency: cur}, warning
}

// shortDate reads "7 Nov 2026" / "07 Nov 2026".
func shortDate(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	t, err := time.Parse("2 Jan 2006", s)
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// longDate reads "28 October 2026".
func longDate(s string) string {
	t, err := time.Parse("2 January 2006", strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// asOf reads "Wednesday, 25 November 2026. 21:29:46" as an RFC 3339 time in Malaysia.
func asOf(s string) string {
	t, err := time.ParseInLocation("Monday, 2 January 2006. 15:04:05", strings.TrimSpace(s), myt)
	if err != nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

var nonDigit = regexp.MustCompile(`[^0-9]`)

func last4(num string) string {
	d := nonDigit.ReplaceAllString(num, "")
	if len(d) <= 4 {
		return d
	}
	return d[len(d)-4:]
}

// accountKey identifies an account across responses: a deposit by its digits,
// a card by its last four. (The history request also carries the deposit
// number padded with zeros to 19 digits; the accounts response registers that
// form as an alias, since trimming zeros could eat the number's own.)
func accountKey(num string) string {
	if strings.ContainsAny(num, "xX*") {
		return "card:" + last4(num)
	}
	return "acct:" + nonDigit.ReplaceAllString(num, "")
}

// cursorKey treats an empty cursor and one of all zeros as the first page.
func cursorKey(s string) string {
	if strings.Trim(s, "0") == "" {
		return ""
	}
	return s
}

// Summary is one line on what was seen for the account.
func (a *Account) Summary() string {
	name := a.Name
	if name == "" {
		name = a.Number
	}
	line := fmt.Sprintf("%-34s", name+" ·"+a.Last4)
	if a.Balance != nil {
		line += fmt.Sprintf(" balance %s", Money(*a.Balance))
	}
	switch {
	case !a.Posted.Seen:
		line += "  · history not opened"
	case a.Posted.Complete:
		line += fmt.Sprintf("  · %d rows, all of the last %d days", len(a.Posted.Rows), a.Posted.Window)
	default:
		line += fmt.Sprintf("  · %d rows, complete from %s (older pages not opened)", len(a.Posted.Rows), a.Posted.From)
	}
	if a.Kind == "card" {
		if a.Held.Seen {
			line += fmt.Sprintf("  · %d pending", len(a.Held.Rows))
		} else {
			line += "  · pending not opened"
		}
	}
	return line
}

// Money formats sen as 1,234.56 with a leading minus.
func Money(s int64) string {
	neg := s < 0
	if neg {
		s = -s
	}
	whole, frac := s/100, s%100
	str := fmt.Sprintf("%d", whole)
	for i := len(str) - 3; i > 0; i -= 3 {
		str = str[:i] + "," + str[i:]
	}
	out := fmt.Sprintf("%s.%02d", str, frac)
	if neg {
		out = "-" + out
	}
	return out
}
