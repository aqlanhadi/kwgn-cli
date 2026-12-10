package m2u

import (
	"encoding/json"
	"testing"
	"time"
)

// Shapes as served on 2026-11-25; numbers and names invented.
const casaDash = `{"accSummary":[
 {"longName":"Savings Account-i","displayNumber":"112233445500","accIDNum":"1122334455000000000","type":"S",
  "pageData":{"lastUpdated":"Wednesday, 25 November 2026. 21:29:46","primaryBalance":{"value":"413.13"}},
  "killSwitchStatus":{"status":"suspended"}}]}`

const cardDash = `{"accSummary":[
 {"longName":"Maybankard 2 MasterCard Platinum","displayNumber":"xxxx-xxxx-xxxx-1111","accIDNum":"xxxx-xxxx-xxxx-1111","type":"C",
  "panelData":[{"label":"Statement date","value":"28 October 2026"}],
  "pageData":{"lastUpdated":"Wednesday, 25 November 2026. 21:30:51","outstanding":{"value":1061.95},"statementBalance":{"value":0.0}}},
 {"longName":"Maybank Visa Debit Card","displayNumber":"xxxx-xxxx-xxxx-7777","type":"Z"}]}`

func ex(endpoint string, params map[string]string, body string) Exchange {
	return Exchange{At: time.Date(2026, 11, 25, 13, 30, 0, 0, time.UTC), Endpoint: endpoint, Params: params, Body: json.RawMessage(body)}
}

func TestParse(t *testing.T) {
	dep := func(cursor, tt string) map[string]string {
		return map[string]string{"accountNumber": "1122334455000000000", "displayNumber": "112233445500", "type": "S",
			"timeSpan": "30", "transactionType": tt, "reqInfo[retrievalReference]": cursor}
	}
	card := func(cursor, tt string) map[string]string {
		return map[string]string{"accountNumber": "xxxx-xxxx-xxxx-1111", "displayNumber": "xxxx-xxxx-xxxx-1111", "type": "C",
			"accountType": "C", "timeSpan": "30", "transactionType": tt, "reqInfo[retrievalReference]": cursor}
	}
	c := &Capture{Source: "m2u", EndedAt: time.Date(2026, 11, 25, 13, 35, 0, 0, time.UTC), Exchanges: []Exchange{
		ex(EndpointAccounts, map[string]string{"dashboardType": "casa"}, casaDash),
		ex(EndpointHistory, dep("", ""), `{"reqInfo":{"showMore":true,"retrievalReference":"A1"},"transaction":[
			{"amount":"-26.5","transactionDate":"25 Nov 2026","postingDate":"25 Nov 2026","description":"DUITNOW PAYMENT      EasyEat  * 42"},
			{"amount":"425.52","transactionDate":"24 Nov 2026","postingDate":"24 Nov 2026","description":"0014667421  2026-11- ACME IBG"}]}`),
		// a filtered view is ignored
		ex(EndpointHistory, dep("", "m2uTransaction"), `{"reqInfo":{"showMore":false},"transaction":[{"amount":"-1.0","transactionDate":"1 Nov 2026","description":"X"}]}`),
		ex(EndpointHistory, dep("A1", ""), `{"reqInfo":{"showMore":true,"retrievalReference":"A2"},"transaction":[
			{"amount":"-1123.87","transactionDate":"3 Nov 2026","postingDate":"3 Nov 2026","description":"00 AMERICAN EXPRESS CR* XXXX"}]}`),
		// the same page opened twice: counted once
		ex(EndpointHistory, dep("A1", ""), `{"reqInfo":{"showMore":true,"retrievalReference":"A2"},"transaction":[
			{"amount":"-1123.87","transactionDate":"3 Nov 2026","postingDate":"3 Nov 2026","description":"00 AMERICAN EXPRESS CR* XXXX"}]}`),
		ex(EndpointAccounts, map[string]string{"dashboardType": "cards"}, cardDash),
		ex(EndpointHistory, card("000000000000000000000000", ""), `{"reqInfo":{"retrievalMode":1,"showMore":false,"retrievalReference":""},"transaction":[
			{"foreignAmount":"-0.0","amount":"-50.0","transactionDate":"23 Nov 2026","postingDate":"23 Nov 2026","description":"ECS* SETEL VENTURES      Kuala Lumpur MY"},
			{"amount":"439.88","transactionDate":"03 Nov 2026","postingDate":"03 Nov 2026","description":"PYMT@MAYBANK2U.COM"}]}`),
		ex(EndpointHistory, card("000000000000000000000000", "unsettledTransactions"), `{"reqInfo":{"retrievalMode":"1","showMore":false,"retrievalReference":""},"transaction":[
			{"amount":"-42.9","transactionDate":"23 Nov 2026","description":"Q BISTRO - PUTRAJAYA PUTRAJAYA MYS"}]}`),
	}}
	s := Parse(c)
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings: %v", s.Warnings)
	}
	if len(s.Accounts) != 2 {
		t.Fatalf("accounts: %d (a debit card is not an account)", len(s.Accounts))
	}
	d, k := s.Accounts[0], s.Accounts[1]
	if d.Kind != "deposit" || d.Number != "112233445500" || *d.Balance != 41313 || d.BalanceAsOf != "2026-11-25T21:29:46+08:00" {
		t.Errorf("deposit: %+v", d)
	}
	if !d.Posted.Seen || d.Posted.Complete || d.Posted.Pages != 2 || len(d.Posted.Rows) != 3 || d.Posted.From != "2026-11-04" {
		t.Errorf("deposit listing: %+v", d.Posted)
	}
	if r := d.Posted.Rows[0]; r.Amount != -2650 || r.Description != "DUITNOW PAYMENT EASYEAT * 42" || r.Type("deposit") != "debit" {
		t.Errorf("deposit row: %+v", r)
	}
	if k.Kind != "card" || k.Last4 != "1111" || *k.Balance != 106195 || *k.StatementBalance != 0 || k.StatementDate != "2026-10-28" {
		t.Errorf("card: %+v", k)
	}
	if !k.Posted.Complete || k.Posted.From != "2026-10-26" || len(k.Posted.Rows) != 2 {
		t.Errorf("card listing: %+v", k.Posted)
	}
	if r := k.Posted.Rows[0]; r.Amount != 5000 || r.Type("card") != "debit" {
		t.Errorf("a card purchase is a positive debit: %+v", r)
	}
	if r := k.Posted.Rows[1]; r.Amount != -43988 || r.Type("card") != "credit" || r.Date != "2026-11-03" {
		t.Errorf("a card payment is a negative credit: %+v", r)
	}
	if !k.Held.Seen || !k.Held.Complete || len(k.Held.Rows) != 1 || k.Held.Rows[0].Amount != 4290 || k.Held.Rows[0].PostingDate != "" {
		t.Errorf("held: %+v", k.Held)
	}
}

func TestSen(t *testing.T) {
	for in, want := range map[string]int64{`"RM1,061.95"`: 106195, `"-26.5"`: -2650, `1061.95`: 106195, `"-RM584.57"`: -58457, `0.0`: 0, `"10940.0"`: 1094000} {
		if got, ok := sen(json.RawMessage(in)); !ok || got != want {
			t.Errorf("sen(%s) = %d, %v; want %d", in, got, ok, want)
		}
	}
	if _, ok := sen(json.RawMessage(`"1.005"`)); ok {
		t.Error("a fraction of a sen must be refused")
	}
}

func TestCleanKeepsOnlyWhatACaptureMayHold(t *testing.T) {
	c := &Capture{Exchanges: []Exchange{
		{Endpoint: EndpointHistory, Params: map[string]string{"timeSpan": "30", "BV_SessionID": "secret", "SECONDARY_TOKEN": "x"}, Body: json.RawMessage(`{}`)},
		{Endpoint: "/home/m2u/common/mbbLogin.do", Body: json.RawMessage(`{}`)},
		{Endpoint: EndpointAccounts, Body: json.RawMessage(`not json`)},
	}}
	c.Clean()
	if len(c.Exchanges) != 1 {
		t.Fatalf("kept %d exchanges, want 1", len(c.Exchanges))
	}
	if p := c.Exchanges[0].Params; len(p) != 1 || p["timeSpan"] != "30" {
		t.Errorf("params %v: session fields must be dropped", p)
	}
}

// Shapes as served on 2026-12-10 (a trip to Batam and Singapore); merchants and numbers invented.
func TestForeignOf(t *testing.T) {
	cases := []struct {
		name, amt, label, desc string
		rm                     int64 // the row's RM amount, issuer sign
		want                   *Foreign
		warns                  bool
	}{
		{"card, posted, S$", `"-210.0"`, `"S&#36;"`, "NETS RETAIL*SHOP AP SINGAPORE SG", 69761, &Foreign{21000, "SGD"}, false},
		{"card refund", `"1.0"`, `"S&#36;"`, "BIKE SHARE AP SG SG", -325, &Foreign{-100, "SGD"}, false},
		{"card, held, SGD", `"-282.33"`, `"SGD"`, "HOTEL BOOKING AMSTERDAM 1017 CE 000", 90401, &Foreign{28233, "SGD"}, false},
		{"card, US$", `"-21.6"`, `"US&#36;"`, "SOME SUB SAN FRANCISCOUS", 9034, &Foreign{2160, "USD"}, false},
		{"card, IDR", `"-832700.0"`, `"IDR"`, "SEAFOOD AP BATAM ID", 19485, &Foreign{83270000, "IDR"}, false},
		{"card, IDR in exponent form", `"-1.25E7"`, `"IDR"`, "HOTEL AP BATAM ID", 290000, &Foreign{1250000000, "IDR"}, false},
		{"card, IDR as a number with separators", `"1,104,000.00"`, `"IDR"`, "HOTEL AP BATAM ID", 25382, &Foreign{110400000, "IDR"}, false},
		{"card, ringgit (None)", `"None"`, `"None"`, "ECS* SETEL KUALA LUMPUR MY", 5000, nil, false},
		{"card, ringgit (-0.0)", `"-0.0"`, `null`, "SHOP KUALA LUMPUR MY", 5000, nil, false},
		{"card, ringgit (empty)", `""`, `""`, "SHOP KUALA LUMPUR MY", 5000, nil, false},
		{"card, an unknown label", `"-9.0"`, `"Z&#36;"`, "SHOP", 300, &Foreign{900, "Z$"}, true},
		{"card, an unreadable amount", `"abc"`, `"SGD"`, "SHOP", 300, nil, true},
		{"card, an amount but no label", `"-9.0"`, `""`, "SHOP", 300, nil, true},
		{"MAE, QR abroad", `""`, `""`, "QR12345678 SOME SHOP GRAND BATAM *IDR 200000.00", -4568, &Foreign{-20000000, "IDR"}, false},
		{"MAE, QR abroad, joined", `""`, `""`, "QR12345678 SOME RESTAURANT P*SGD 12.50", -4062, &Foreign{-1250, "SGD"}, false},
		{"MAE, debit card abroad", `""`, `""`, "SGD15.75 SOME CAFE*FIRST BOW* , SG", -5178, &Foreign{-1575, "SGD"}, false},
		{"MAE, a refund abroad", `""`, `""`, "QR12345678 SOME SHOP *IDR 20000.00", 460, &Foreign{2000000, "IDR"}, false},
		{"MAE, a rent note", `""`, `""`, "MBB CT SOMEONE BINTI X* DEC 2026 RENT", -170000, nil, false},
		{"MAE, a QR reference", `""`, `""`, "DUITNOW QR SOME STALL * QR80303502", -950, nil, false},
		{"MAE, three capitals that aren't a currency", `""`, `""`, "SOMETHING *ABC 12.50", -950, nil, false},
		{"MAE, ringgit spelled out", `""`, `""`, "SOMETHING *MYR 12.50", -950, nil, false},
	}
	for _, c := range cases {
		got, w := foreignOf(json.RawMessage(c.amt), json.RawMessage(c.label), c.desc, c.rm)
		if (w != "") != c.warns {
			t.Errorf("%s: warning %q", c.name, w)
		}
		switch {
		case (got == nil) != (c.want == nil):
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		case got != nil && *got != *c.want:
			t.Errorf("%s: got %+v, want %+v", c.name, *got, *c.want)
		}
	}
}

func TestParseKeepsForeign(t *testing.T) {
	card := func(tt string) map[string]string {
		return map[string]string{"displayNumber": "xxxx-xxxx-xxxx-1111", "type": "C", "accountType": "C", "timeSpan": "30", "transactionType": tt}
	}
	dep := map[string]string{"displayNumber": "112233445500", "type": "D", "timeSpan": "30"}
	c := &Capture{Exchanges: []Exchange{
		ex(EndpointHistory, card(""), `{"reqInfo":{"showMore":false},"transaction":[
			{"foreignAmount":"-282.33","foreignAmountCurrency":"S&#36;","amount":"-926.75","amountCurrency":"RM","transactionDate":"24 Nov 2026","postingDate":"24 Nov 2026","description":"HOTEL ON BOOKING AMSTERDAM NL"},
			{"foreignAmount":"-0.0","foreignAmountCurrency":"None","amount":"-50.0","amountCurrency":"RM","transactionDate":"23 Nov 2026","postingDate":"23 Nov 2026","description":"ECS* SETEL MY"}]}`),
		ex(EndpointHistory, card("unsettledTransactions"), `{"reqInfo":{"showMore":false},"transaction":[
			{"foreignAmount":"-282.33","foreignAmountCurrency":"SGD","amount":"-904.01","amountCurrency":"RM","transactionDate":"24 Nov 2026","description":"HOTEL BOOKING AMSTERDAM 1017 CE 000"}]}`),
		ex(EndpointHistory, dep, `{"reqInfo":{"showMore":false},"transaction":[
			{"foreignAmount":"","foreignAmountCurrency":"","amount":"-45.68","amountCurrency":"RM","transactionDate":"2 Dec 2026","postingDate":"2 Dec 2026","description":"QR12345678 SOME SHOP GRAND BATAM *IDR 200000.00"}]}`),
	}}
	s := Parse(c)
	if len(s.Warnings) != 0 {
		t.Fatalf("warnings: %v", s.Warnings)
	}
	var k, d *Account
	for _, a := range s.Accounts {
		if a.Kind == "card" {
			k = a
		} else {
			d = a
		}
	}
	if f := k.Posted.Rows[0].Foreign; f == nil || *f != (Foreign{28233, "SGD"}) || k.Posted.Rows[0].Amount != 92675 {
		t.Errorf("posted card row: %+v %+v", k.Posted.Rows[0], f)
	}
	if k.Posted.Rows[1].Foreign != nil {
		t.Errorf("a ringgit row has no foreign amount: %+v", k.Posted.Rows[1].Foreign)
	}
	if f := k.Held.Rows[0].Foreign; f == nil || *f != (Foreign{28233, "SGD"}) {
		t.Errorf("held card row: %+v", f)
	}
	if f := d.Posted.Rows[0].Foreign; f == nil || *f != (Foreign{-20000000, "IDR"}) || d.Posted.Rows[0].Description != "QR12345678 SOME SHOP GRAND BATAM *IDR 200000.00" {
		t.Errorf("deposit row: %+v %+v", d.Posted.Rows[0], f)
	}
}
