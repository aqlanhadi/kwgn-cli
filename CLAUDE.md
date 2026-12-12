# CLAUDE.md

Guidance for Claude Code in this repository.

## What this is

**kwgn** extracts structured data from Malaysian financial statements, and does nothing else.
It is a Go module (`github.com/aqlanhadi/kwgn-cli`) with three faces:

- a **library**, `extractor.ExtractFile` / `extractor.ExtractDir`, which kwgn-ledger imports;
- a **CLI**: `kwgn extract` (JSON to stdout), `kwgn serve` (HTTP `POST /extract`), `kwgn tng` (portal sync), and
  `kwgn m2u show` (inspect a Maybank2u capture);
- an **HTTP API** (`api/server.go`).

Storing, classifying and checking the data belongs to **kwgn-ledger** (`../kwgn-ledger`). There is
no database code here; the old Postgres `import` command was removed on 2026-11-24.

Formats: Maybank CASA/MAE PDFs (`mbb_mae_and_casa`), Maybank 2 card PDFs, one statement per card
(`mbb_2_cc`), TnG eWallet PDFs (`tng`), TnG email statements (`tng_email`), TnG card CSV exports
(`tng_csv_export`).

## Commands

```bash
go build -o kwgn .            # or: make build / make build-linux
go test ./...
./kwgn extract -f <file-or-folder> [--transaction-only|--statement-only] [--statement-type MAYBANK_2_CC]
./kwgn extract -f statement.pdf --text-only     # raw PDF text, for debugging a pattern
./kwgn serve --port 8080
./kwgn tng login | sync | status | logout
```

## Layout

```
extractor/extract.go     dispatch: ExtractFile, ExtractDir, ProcessReaderMulti, CLI output shaping
extractor/common/        types.go (Statement, Account, Transaction), patterns.go (every format's regexes),
                         PDF row extraction, decimal/date helpers
extractor/<format>/      one package per statement format, each with Extract(...)
integrations/tng/        TnG portal client + on-disk row store (~/kwgn-data/tng/*.json)
api/                     HTTP server
cmd/                     cobra commands
```

**No configuration file.** A statement format's patterns are facts about the issuer's layout, so they
live in `extractor/common/patterns.go` and are read through `common.Pattern(format, key)`. Account
number, product name (`AccountName` is the product the statement prints, e.g. `MAE`), `AccountType`,
`Institution` and `BalanceBasis` all come from the document.

Detection without `--statement-type`: CSVs by header; PDFs try `MAYBANK_2_CC` (multi-card) first, then
`MAYBANK_CASA_AND_MAE`, `TNG`, `TNG_EMAIL`, taking the first that yields an account or rows.

## Rules

- **Money is `decimal.Decimal`** (shopspring), never `float64`.
- **Sign convention** is baked into `amount` by account type: cash debit negative / credit positive;
  card debit positive / credit negative, so `starting + total_debit + total_credit = ending` holds for both.
- A change to an extractor must keep the output of the real statement folder byte-identical unless the
  change is meant to alter it. Check by extracting the folder with the old and new binary and `cmp`
  the JSON; kwgn-ledger's layer-1 checks are the second line.
- Statement types are upper snake case (`MAYBANK_CASA_AND_MAE`).

## Adding a statement format

1. `extractor/<format>/extract.go` with `Extract(path string, rows *[]string) common.Statement`
   (set `Account.Institution`, `Account.AccountType` and `BalanceBasis`).
2. Its patterns under `statement.<FORMAT>.patterns` in `extractor/common/patterns.go`.
3. Register it in `processStatementByType` and, if it should be auto-detected, `pdfFormats`.
4. Tests in `extractor/<format>/extract_test.go`, with anonymised text rows.

## TNG CSV Export Extractor

The `TNG_CSV_EXPORT` extractor handles CSV files exported from TNG eWallet's transaction history feature.

### Features
- **Auto-detection**: CSV files are automatically detected by their header signature (no need to specify `--type`)
- Parses TNG CSV export format with columns: MFG Number, Trans. No., Transaction Date/Time, etc.
- Groups transactions by MFG Number (card number), creating one statement per card
- Carries extra CSV fields in `Transaction.Data` (sector, entry/exit locations, vehicle info)
- Uses Transaction ID as `ref`
- Calculates and validates balances automatically

### Overlapping exports
TNG CSV exports overlap across files. Every TNG CSV statement uses the sentinel date 2000-01-01 so an importer can dedupe on the transaction reference (the Transaction ID).

### Transaction `data`
`Transaction.Data` carries the extra TNG fields:
```json
{
  "mfg_number": "2222222222",
  "trans_no": "62894",
  "posted_date": "2025-11-29T00:00:00+08:00",
  "sector": "PARKING",
  "entry_location": "THE MET CORPORATE TOWER",
  "entry_sp": "TC_A18",
  "exit_location": "THE MET CORPORATE TOWER",
  "exit_sp": "TC_A18",
  "reload_location": "",
  "vehicle_class": "00",
  "device_no": "",
  "vehicle_number": ""
}
```

## TNG Portal Sync (`kwgn tng`)

`integrations/tng` pulls history straight from the Touch 'n Go consumer portal's private APIs (read from the portal's JavaScript, not published; expect breakage).

```bash
./kwgn tng login    # prints a QR in the terminal (--open for an image); scan it in the TNG eWallet app
./kwgn tng sync     # merges into ~/kwgn-data/tng/{ewallet,card,rfid}.json; shows the login QR first if not signed in
./kwgn tng status   # shows when the login expires, and which days are covered
```

- **Coverage** (`~/kwgn-data/tng/coverage.json`, `integrations/tng/coverage.go`): the days each source was fetched completely (rows received = count the portal reported). The newest 14 days are never counted (late posting; the next sync confirms them). The eWallet keeps about 13 months (measured 2026-10-12), so eWallet days older than 365 days at fetch time are not counted, and a gap older than that is reported `LOST`; card/RFID retention is unknown and not applied. Coverage means "fetched everything listed", not "proven": the card's running balance proves completeness, the eWallet needs a balance from the app.

- **Login lasts 30 minutes** (access token 5 min, renewed automatically with the refresh token; the refresh token cannot be extended). Unattended sync is not possible: each sync session starts with a QR scan. The session file lives in the OS config dir (`~/Library/Application Support/kwgn/tng-session.json`), mode 0600.
- **Two sites.** eWallet: `api-eportal.tngdigital.com.my/v1/`, `Authorization: <token>`, 90-day windows, 10 rows per page, ~2 years back (422 beyond). Card + RFID: `consumer2.touchngo.com.my/mx/api/v1/`, entered by SSO via `auth/tngd/bind/verify` → `sso-login-authenticate`; year windows, 1000-row pages, history back to 2021.
- **The card portal issues its token once per eWallet login.** A second SSO answers `000` with no token, so the token is saved in the session file.
- **Rows are stored raw and merged by key** (`walletRef`; `cardMfgNo|txSeqNo|txId`; RFID `id`). The eWallet drops rows older than ~13 months, so the on-disk files are the only long-term record; never overwrite them with a fresh pull.
- kwgn-ledger reads these files through `tng.LoadRows`. RFID tolls also appear in the eWallet history, and card reloads appear on both the eWallet and card side, so only the eWallet is a ledger there.

## Maybank2u between statements (`integrations/m2u`)

`kwgn` does not log in to Maybank2u. The **extension** in `integrations/m2u/extension` (Manifest V3, loaded
unpacked; fixed ID `ehcmmlpbafhenojikabmgpjihcfcfphn` from the `key` in its manifest, which kwgn-ledger trusts
on `/api/m2u/*` only) runs in the owner's Chrome. `hook.js` does nothing while the address is `login.do`;
afterwards it copies the responses of `m2uDashboardNavigation.do` (accounts, balances, card statement date)
and `m2uAccountInfoTransHistory2.do` (history; `transactionType=unsettledTransactions` is a card's pending
list), keeping only the request fields in `keptParams`. `worker.js` keeps the visit in session storage and
posts it to kwgn-ledger (`/api/m2u/preview` for the popup's hints, `/api/m2u/capture` to save and import),
by default the main copy on hub.local (its `*.ts.net` address, set in the untracked `extension/local.js` copied
from `local.example.js`, so Tailscale must be on); the popup
can point it elsewhere, and "Back to the hub" undoes that. A saved address on this Mac (127.0.0.1 / localhost, from
before the move) is dropped on start-up, since the Mac's copy is frozen.

- **A restart mid-visit** (Reload in `chrome://extensions`, an update) cuts the open Maybank2u tabs off: `relay.js`
  there can't reach the extension ("Extension context invalidated") and the visit so far is gone (session storage
  starts empty). The cut-off relay stops listening, and `worker.js` puts a fresh `relay.js` into each open
  Maybank2u tab on `onInstalled` (the `scripting` permission and the site's host permission), so pages read after
  the restart are kept without reloading the tab: `hook.js` lives in the page and never stopped. The worker keeps an
  exchange once even if two relays pass it, and a page that fails to save doesn't stall the ones after it.

- `m2u.Parse` turns a `Capture` into a `Snapshot`: per account the balance shown and the listings, each
  followed page by page from its first page along the cursor (`retrievalReference`). Filtered views (M2U-only,
  debit-card-only) are ignored. Amounts come from the cash side on cards too, so card amounts are negated.
- **Other currencies.** `amount` is always RM (`amountCurrency` "RM" on every row seen). A row spent abroad also
  carries `Row.Foreign`: hundredths of that currency (two places for every currency, IDR included), in the row's
  sign, and the ISO code. Cards give it in `foreignAmount` / `foreignAmountCurrency`, whose label is HTML-escaped
  display text that differs between lists for one currency (posted `S&#36;`, `US&#36;`; held `SGD`), mapped in
  `currencySymbols`; an unknown label is kept as shown, with a warning. The deposit side leaves those fields empty
  and prints it in the description only: a cross-border QR ends `*IDR 200000.00`, a debit card abroad starts
  `SGD15.75 `, read only for codes in `knownCurrencies`. `Description` is never changed by this: kwgn-ledger keys
  pending rows on it.
- The popup (`popup.html`/`popup.js`, in kwgn's design language: Fraunces and Borel in `extension/fonts/`, SIL OFL)
  says what the extension reads and never touches, and per account what was seen (balance, rows read, rows since the
  ledger's last statement, from `/api/m2u/preview`) and what it still needs, plus a list of what was copied (page kind
  and last four digits only). The Maybank mark is Chrome's own copy of the site's icon (the `favicon` permission);
  the toolbar icon is drawn in `worker.js`, so the extension ships no images.
- `kwgn m2u show <capture.json>` prints what a capture holds.
- **No launched browser.** Maybank2u's login stalls in any Chrome started with `--remote-debugging-port`, even
  with nothing attached (tested 2026-11-25), so a watcher that opens Chrome cannot work. Don't reintroduce one.
- What the site serves is written up in the docs repo, `m2u-live-feed.md`.

## Dependencies

dslipak/pdf (PDF text), shopspring/decimal (money), spf13/cobra + viper (CLI flags; viper also parses
the embedded pattern table privately).
