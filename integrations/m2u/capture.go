// Package m2u reads Maybank2u by watching, never by driving.
//
// The reading happens in the owner's own browser, through the extension in
// ./extension: once they have logged in (it does nothing on the login page), it
// copies the responses the pages already load that carry balances and
// transactions, and hands them to kwgn-ledger. It never clicks, types or sends
// a request to the bank, and the login never passes through kwgn.
//
// A Chrome started by a program cannot be used instead: Maybank2u's login
// stalls in any Chrome launched with a DevTools port, even with nothing
// attached (tested 2026-11-25), so kwgn cannot open a window and listen.
//
// Parse turns a Capture into a Snapshot: per account, the balance the bank
// showed and the rows it listed, posted and (for cards) still pending.
//
// What the site serves was mapped on 2026-11-25; the notes live in the docs
// repo (m2u-live-feed.md).
package m2u

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Endpoints whose responses are kept: the accounts with their balances, and
// transaction history (posted and pending).
const (
	EndpointAccounts = "/home/m2u/m1000/m2uDashboardNavigation.do"
	EndpointHistory  = "/home/m2u/m1000/m2uAccountInfoTransHistory2.do"
)

// keptParams are the only request fields saved (the extension's hook.js keeps
// the same list). Everything else in the body (BV_SessionID, BV_EngineID,
// SECONDARY_TOKEN, ...) is session state and never leaves the page.
var keptParams = []string{
	"dashboardType", "accountNumber", "displayNumber", "accountCode", "accountType", "type",
	"transactionType", "timeSpan", "reqInfo[retrievalReference]", "FDName",
}

// Exchange is one response kept, with the request fields that say what it is.
type Exchange struct {
	At       time.Time         `json:"at"`
	Endpoint string            `json:"endpoint"`
	Params   map[string]string `json:"params"`
	Body     json.RawMessage   `json:"body"`
}

// Capture is everything kept from one visit.
type Capture struct {
	Source    string     `json:"source"` // "m2u"
	Version   int        `json:"version"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   time.Time  `json:"ended_at"`
	Exchanges []Exchange `json:"exchanges"`
}

// ExtensionID is the extension's fixed ID (from the key in its manifest), so
// kwgn-ledger can accept writes from it and from no other extension.
const ExtensionID = "ehcmmlpbafhenojikabmgpjihcfcfphn"

// Clean keeps only what a capture may hold, whatever sent it: exchanges from
// the two endpoints, each with only the kept request fields.
func (c *Capture) Clean() {
	keep := map[string]bool{}
	for _, k := range keptParams {
		keep[k] = true
	}
	out := c.Exchanges[:0]
	for _, ex := range c.Exchanges {
		if ex.Endpoint != EndpointAccounts && ex.Endpoint != EndpointHistory || !json.Valid(ex.Body) {
			continue
		}
		p := map[string]string{}
		for k, v := range ex.Params {
			if keep[k] {
				p[k] = strings.TrimSpace(v)
			}
		}
		ex.Params = p
		out = append(out, ex)
	}
	c.Exchanges = out
}

// Save writes the capture to dir as m2u-<time>.json (readable by the owner
// only: it holds account numbers and balances) and returns the path.
func (c *Capture) Save(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return "", err
	}
	t := c.EndedAt
	if t.IsZero() {
		t = c.StartedAt
	}
	path := filepath.Join(dir, "m2u-"+t.In(myt).Format("20060102-150405")+".json")
	return path, os.WriteFile(path, b, 0o600)
}

// Load reads a saved capture.
func Load(path string) (*Capture, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Capture
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("m2u: %s: %w", path, err)
	}
	if c.Source != "m2u" {
		return nil, fmt.Errorf("m2u: %s is not a Maybank2u capture", path)
	}
	return &c, nil
}
