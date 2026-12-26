package live

import (
	"cmp"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

const (
	importBody    = 4 << 20 // of the request
	maxImportRows = 20_000  // of one file
	maxFills      = 100_000 // stored per account, imported or read
	shownErrors   = 20
)

// dollars are the assets counted as US dollars. BNFCR is what Binance futures
// credits European users with, at one dollar.
var dollars = []string{"", "USD", "USDT", "USDC", "FDUSD", "BUSD", "TUSD", "USD1", "BNFCR"}

// Dollar reports that an amount in asset counts as US dollars.
func Dollar(asset string) bool { return slices.Contains(dollars, asset) }

// columns are the names a file may give what a fill has, without spaces,
// punctuation and case. The first is the one the documentation uses. Those of
// Binance's futures trade history come from descriptions by others, not from
// Binance: unverified.
var columns = map[string][]string{
	"time":          {"time", "date", "datetime", "timestamp", "tradetime", "executedat", "createdat", "createtime"},
	"symbol":        {"symbol", "pair", "contract", "market", "instrument", "ticker"},
	"side":          {"side", "direction", "tradeside"},
	"qty":           {"qty", "quantity", "size", "executed", "filled", "execqty", "filledqty", "contracts"},
	"price":         {"price", "execprice", "fillprice", "tradeprice", "avgprice"},
	"fee":           {"fee", "fees", "commission", "execfee", "tradingfee"},
	"fee_asset":     {"feeasset", "feecoin", "feecurrency", "feetoken", "commissionasset"},
	"realized_pnl":  {"realizedpnl", "realizedprofit", "realisedpnl", "realisedprofit", "closedpnl", "execpnl", "pnl"},
	"position_side": {"positionside"},
	"id":            {"id", "tradeid", "execid", "fillid"},
	"order_id":      {"orderid", "orderno"},
	"maker":         {"maker", "role", "liquidity", "tradescope"},
}

var needed = []string{"time", "symbol", "side", "qty", "price"}

// RowError is a row of the file that could not be read.
type RowError struct {
	Row     int    `json:"row"` // as a spreadsheet numbers it
	Message string `json:"message"`
}

// parsed is a file of fills.
type parsed struct {
	fills  []Fill // in the file's order
	rows   int
	errors []RowError
	zone   string // the time zone the file states ("UTC+8"), "" when it states none
}

var (
	notWord    = regexp.MustCompile(`[^a-z]`)
	zoneSuffix = regexp.MustCompile(`(?i)\(?(?:utc|gmt)\s*(?:([+-])\s*(\d{1,2})(?::?(\d{2}))?)?\)?\s*$`)
	grouped    = regexp.MustCompile(`^[+-]?\d{1,3}(,\d{3})+(\.\d+)?$`)
	withAsset  = regexp.MustCompile(`^([+-]?[\d.,]+(?:[eE][+-]?\d+)?)\s*([A-Za-z][0-9A-Za-z]{1,9})$`)
	exponent   = regexp.MustCompile(`^[eE]\d+$`)
	coinMargin = regexp.MustCompile(`USD_(PERP|\d{6})$`)
)

// header maps our columns to their place in record; ok when it has all a fill needs.
func header(record []string) (at map[string]int, zone string, offset *time.Duration, missing []string) {
	at = map[string]int{}
	for i, cell := range record {
		cell = strings.TrimSpace(strings.TrimPrefix(cell, "\ufeff"))
		var z string
		var off *time.Duration
		if m := zoneSuffix.FindStringSubmatch(cell); m != nil {
			z, off = "UTC", new(time.Duration)
			cell = strings.TrimSuffix(cell, m[0])
			if m[1] != "" {
				hours, _ := strconv.Atoi(m[2])
				minutes, _ := strconv.Atoi(cmp.Or(m[3], "0"))
				*off = time.Duration(hours)*time.Hour + time.Duration(minutes)*time.Minute
				if m[1] == "-" {
					*off = -*off
				}
				z = "UTC" + m[1] + m[2]
				if minutes > 0 {
					z += ":" + m[3]
				}
			}
		}
		name := notWord.ReplaceAllString(strings.ToLower(cell), "")
		for column, names := range columns {
			if _, taken := at[column]; !taken && slices.Contains(names, name) {
				at[column] = i
				if column == "time" && off != nil {
					zone, offset = z, off
				}
			}
		}
	}
	for _, column := range needed {
		if _, ok := at[column]; !ok {
			missing = append(missing, column)
		}
	}
	return at, zone, offset, missing
}

// parseCSV reads a file of fills. Times without a zone are at offset from UTC
// unless the header states one. Its errors never repeat what the file says.
func parseCSV(text string, offset time.Duration) (parsed, error) {
	var out parsed
	text = strings.TrimPrefix(text, "\ufeff")
	switch {
	case strings.TrimSpace(text) == "":
		return out, bad("The file is empty.")
	case strings.HasPrefix(text, "PK\x03\x04"):
		return out, bad("This is an Excel file. Open it, save it as CSV, and choose that one.")
	case !strings.ContainsAny(text, ",;\t") && secretLike(text):
		return out, bad("%s", SecretRefusal)
	}
	var missing []string
	for _, comma := range []rune{',', ';', '\t'} {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma, r.FieldsPerRecord, r.LazyQuotes, r.TrimLeadingSpace = comma, -1, true, true
		var at map[string]int
		found := false
		for line := 0; line < 20 && !found; line++ { // some exports begin with a title
			record, err := r.Read()
			if err != nil {
				break
			}
			var stated *time.Duration
			var lacks []string
			at, out.zone, stated, lacks = header(record)
			if found = len(lacks) == 0; found && stated != nil {
				offset = *stated
			} else if !found && len(lacks) <= 2 && (missing == nil || len(lacks) < len(missing)) {
				missing = lacks
			}
		}
		if found {
			return out, out.read(r, at, offset, comma == ';')
		}
	}
	if missing != nil {
		return out, bad("The file has no column for: %s. See the list of column names.", strings.Join(missing, ", "))
	}
	return out, bad("No header row found. The first row must name the columns: time, symbol, side, qty and price.")
}

func (out *parsed) read(r *csv.Reader, at map[string]int, offset time.Duration, decimalComma bool) error {
	seen := map[string]int{}
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line, _ := r.FieldPos(0)
			return bad("The file stops being readable near row %d.", line)
		}
		if strings.TrimSpace(strings.Join(record, "")) == "" {
			continue
		}
		if out.rows++; out.rows > maxImportRows {
			return bad("The file has more than %d rows. Split it by date and import the parts.", maxImportRows)
		}
		line, _ := r.FieldPos(0)
		f, message := readFill(record, at, offset, decimalComma, seen)
		if message != "" {
			out.errors = append(out.errors, RowError{line, message})
			continue
		}
		out.fills = append(out.fills, f)
	}
	if out.rows == 0 {
		return bad("The file has a header but no rows.")
	}
	return nil
}

// readFill is one row, or what is wrong with it.
func readFill(record []string, at map[string]int, offset time.Duration, decimalComma bool, seen map[string]int) (f Fill, wrong string) {
	cell := func(column string) string {
		if i, ok := at[column]; ok && i < len(record) {
			return strings.TrimSpace(record[i])
		}
		return ""
	}
	var ok bool
	if f.At, ok = parseTime(cell("time"), offset); !ok {
		return f, "The time could not be read. Write it as 2026-12-24 09:30:00."
	}
	if f.At.Year() < 2009 || f.At.After(time.Now().Add(24*time.Hour)) {
		return f, "The time is not in the past."
	}
	var err error
	if f.Symbol, f.VenueSymbol, err = parseSymbol(cell("symbol")); err != nil {
		return f, "The symbol could not be read."
	}
	if coinMargin.MatchString(f.VenueSymbol) {
		return f, "Coin-margined contracts can't be imported: their size is in contracts, not in coins."
	}
	if f.Side, f.PositionSide, ok = parseSide(cell("side"), cell("position_side")); !ok {
		return f, "The side must be buy or sell."
	}
	if f.Qty, _, ok = parseNumber(cell("qty"), decimalComma); !ok || f.Qty <= 0 || f.Qty > 1e15 {
		return f, "The quantity must be a number above 0."
	}
	if f.Price, _, ok = parseNumber(cell("price"), decimalComma); !ok || f.Price <= 0 || f.Price > 1e12 {
		return f, "The price must be a number above 0."
	}
	if text := cell("fee"); text != "" && text != "-" {
		if f.Fee, f.FeeAsset, ok = parseNumber(text, decimalComma); !ok || math.Abs(f.Fee) > 1e12 {
			return f, "The fee must be a number."
		}
	}
	if asset := strings.ToUpper(cell("fee_asset")); asset != "" {
		if len(asset) > 10 || notAsset(asset) {
			return f, "The fee's coin could not be read."
		}
		f.FeeAsset = asset
	}
	if text := cell("realized_pnl"); text != "" && text != "-" {
		pnl, _, ok := parseNumber(text, decimalComma)
		if !ok || math.Abs(pnl) > 1e12 {
			return f, "The realized profit must be a number."
		}
		f.RealizedPnl = &pnl
	}
	switch strings.ToLower(cell("maker")) {
	case "maker", "true", "yes":
		f.Maker = new(true)
	case "taker", "false", "no":
		f.Maker = new(false)
	}
	if order := cell("order_id"); len(order) <= 40 && !secretLike(order) {
		f.OrderID = order
	}
	// The same fill keeps its id in every file that has it: the exchange's own
	// where there is one, else the row's content and which of its identical
	// rows it is. The time as written, not as understood: importing again
	// with the right time zone corrects the fills instead of doubling them.
	key := []string{f.VenueSymbol, f.Side}
	id := cell("id")
	if id != "" {
		key = append(key, "id", id)
	} else {
		key = append(key, cell("time"), cell("qty"), cell("price"), cell("fee"), cell("realized_pnl"), cell("order_id"), f.PositionSide)
	}
	text := strings.Join(key, "\x00")
	n := seen[text]
	seen[text]++
	if id != "" && n > 0 {
		return f, "The same trade id is in the file already."
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d", text, n))
	f.ExtID = hex.EncodeToString(sum[:12])
	return f, ""
}

func notAsset(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return (r < 'A' || r > 'Z') && (r < '0' || r > '9') })
}

// parseSide reads buy or sell, and "open long", "close long" and so on, which
// some exchanges write instead.
func parseSide(side, position string) (order, of string, ok bool) {
	switch strings.ToLower(position) {
	case Long, Short:
		of = strings.ToLower(position)
	}
	switch strings.Join(strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(strings.ToLower(side))), " ") {
	case "buy", "b":
		return "buy", of, true
	case "sell", "s":
		return "sell", of, true
	case "open long", "buy long":
		return "buy", Long, true
	case "close long", "sell long":
		return "sell", Long, true
	case "open short", "sell short":
		return "sell", Short, true
	case "close short", "buy short":
		return "buy", Short, true
	}
	return "", "", false
}

// parseNumber reads "1,234.5", "0.0023USDT" and, in a file split by
// semicolons, "1.234,5". A comma that could mean either is refused.
func parseNumber(text string, decimalComma bool) (v float64, asset string, ok bool) {
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\u00a0", " "), "$")
	if m := withAsset.FindStringSubmatch(text); m != nil && !exponent.MatchString(m[2]) { // 1e5 is no amount of a coin E5
		text, asset = m[1], strings.ToUpper(m[2])
	}
	if strings.Contains(text, ",") {
		switch {
		case decimalComma:
			text = strings.ReplaceAll(strings.ReplaceAll(text, ".", ""), ",", ".")
		case grouped.MatchString(text):
			text = strings.ReplaceAll(text, ",", "")
		default:
			return 0, "", false
		}
	}
	if text == "" || strings.Trim(text, "0123456789.+-eE") != "" { // no hex, underscores, Inf or NaN
		return 0, "", false
	}
	v, err := strconv.ParseFloat(text, 64)
	return v, asset, err == nil && finite(v)
}

// parseTime reads an unambiguous time: with the year first, or a count of
// milliseconds or seconds. 03/04/2026 is refused, since it is two days.
func parseTime(text string, offset time.Duration) (time.Time, bool) {
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		switch len(text) {
		case 13:
			return time.UnixMilli(n).UTC(), true
		case 10:
			return time.Unix(n, 0).UTC(), true
		}
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t.UTC(), true
	}
	text = strings.ReplaceAll(strings.Replace(strings.TrimSuffix(text, " UTC"), "T", " ", 1), "/", "-")
	for _, layout := range []string{"2006-1-2 15:4:5", "2006-1-2 15:4"} { // fractions of a second are read too
		if t, err := time.ParseInLocation(layout, text, time.FixedZone("", int(offset/time.Second))); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// replay is what fills add up to: the positions still open, by average entry,
// and what the fills from since on realized after fees in dollars (nothing
// without since). A file rarely goes back to the beginning, so a position may
// have been open before its first row: a fill that realized a profit tells the
// entry the exchange had, and where that is not ours the position is marked
// partial.
// ponytail: a fee in another coin (BNB) is not converted, so not subtracted.
func replay(fills []Fill, since *time.Time) (open []held, result float64) {
	type book struct {
		held
		signed float64 // the size, < 0 for a short
		most   float64 // the largest it ever was, to tell a rest of rounding from a position
		fees   float64
		odd    bool // a fee in another coin
	}
	books := map[bookKey]*book{}
	var order []*book
	for _, f := range inOrder(fills) {
		k := f.book()
		b := books[k]
		if b == nil {
			b = &book{held: held{VenueSymbol: f.VenueSymbol, Symbol: f.Symbol, Hedged: f.PositionSide != ""}}
			books[k] = b
			order = append(order, b)
		}
		qty := f.signed()
		closing := b.signed != 0 && (b.signed > 0) != (qty > 0)
		realized := 0.0
		if f.RealizedPnl != nil {
			realized = *f.RealizedPnl
		} else if closing { // the file has no such column: what the entry here makes it
			realized = math.Copysign(min(f.Qty, math.Abs(b.signed)), b.signed) * (f.Price - b.Entry)
		}
		if since != nil && !f.At.Before(*since) {
			result += realized
			if slices.Contains(dollars, f.FeeAsset) {
				result -= f.Fee
			}
		}
		if realized != 0 && !closing { // it closed something opened before the file begins
			b.partial = true
			continue
		}
		if closing {
			if f.RealizedPnl != nil && realized != 0 {
				closed := min(f.Qty, math.Abs(b.signed))
				if entry := f.Price - math.Copysign(1, b.signed)*realized/closed; entry > 0 {
					b.partial = math.Abs(entry/b.Entry-1) > 0.005
					b.Entry = entry
				}
			}
		} else {
			b.Entry = (b.Entry*math.Abs(b.signed) + f.Price*f.Qty) / (math.Abs(b.signed) + f.Qty)
		}
		before := b.signed
		b.signed += qty
		b.most = max(b.most, math.Abs(b.signed))
		if math.Abs(b.signed) <= b.most*1e-9 {
			b.signed, b.OpenedAt, b.fees, b.odd, b.most = 0, nil, 0, false, 0
			continue
		}
		if before == 0 || (before > 0) != (b.signed > 0) { // opened, or turned over
			if b.OpenedAt = &f.At; before != 0 {
				b.Entry, b.fees, b.odd, b.most = f.Price, 0, false, math.Abs(b.signed)
			}
		}
		if slices.Contains(dollars, f.FeeAsset) {
			b.fees += f.Fee
		} else {
			b.odd = true
		}
	}
	open = []held{}
	for _, b := range order {
		if b.signed == 0 {
			continue
		}
		h := b.held
		h.Qty, h.Side = math.Abs(b.signed), Long
		if b.signed < 0 {
			h.Side = Short
		}
		if !b.odd {
			h.Fees = &b.fees
		}
		open = append(open, h)
	}
	return open, result
}

type importInput struct {
	AccountID string // "" = see Service.own
	Label     string
	CSV       string
	// UTCOffset is what the file's times are ahead of UTC in minutes, when it does not say.
	UTCOffset int
}

func (s *Service) readImport(w http.ResponseWriter, r *http.Request) (in importInput, file parsed, err error) {
	if err := httpx.DecodeLimit(w, r, &in, importBody); err != nil {
		return in, file, bad("%s", err)
	}
	if httpx.HasNUL([]string{in.AccountID, in.Label}) || strings.Contains(in.CSV, "\x00") {
		return in, file, bad("This is not a text file. Export the trades as CSV, or save the spreadsheet as CSV.")
	}
	if in.UTCOffset < -12*60 || in.UTCOffset > 14*60 {
		return in, file, bad("utcOffset must be -720..840 minutes.")
	}
	file, err = parseCSV(in.CSV, time.Duration(in.UTCOffset)*time.Minute)
	return in, file, err
}

// handlePreview is POST /api/live/import/preview: what importing the file would do. It stores nothing.
func (s *Service) handlePreview(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	in, file, err := s.readImport(w, r)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	ids := make([]string, len(file.fills))
	for i, f := range file.fills {
		ids[i] = f.ExtID
	}
	known := 0
	if err := s.d.DB.QueryRow(ctx, "select count(*) from live_fills where user_id = $1 and account_id::text = $2 and ext_id = any($3)", uid, in.AccountID, ids).Scan(&known); err != nil {
		app.WriteError(w, err)
		return
	}
	type symbolCount struct {
		VenueSymbol string `json:"venueSymbol"`
		Symbol      string `json:"symbol"` // "" when Foretrade has none
		Fills       int    `json:"fills"`
	}
	symbols := []symbolCount{}
	var first, last *time.Time
	for _, f := range file.fills {
		if first == nil || f.At.Before(*first) {
			first = &f.At
		}
		if last == nil || f.At.After(*last) {
			last = &f.At
		}
		i := slices.IndexFunc(symbols, func(c symbolCount) bool { return c.VenueSymbol == f.VenueSymbol })
		if i < 0 {
			c := symbolCount{VenueSymbol: f.VenueSymbol}
			if _, ok := market.Lookup(f.Symbol); ok {
				c.Symbol = f.Symbol
			}
			symbols, i = append(symbols, c), len(symbols)
		}
		symbols[i].Fills++
	}
	slices.SortStableFunc(symbols, func(a, b symbolCount) int { return cmp.Compare(b.Fills, a.Fills) })
	open := []Position{}
	held, _ := replay(file.fills, nil)
	for _, h := range held {
		p := h.position("", nil)
		p.Stops = "unknown"
		open = append(open, p)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"rows": file.rows, "fills": len(file.fills), "known": known, "errorCount": len(file.errors), "errors": append([]RowError{}, file.errors[:min(len(file.errors), shownErrors)]...),
		"timeZone": file.zone, "first": first, "last": last, "symbols": symbols, "sample": file.fills[:min(len(file.fills), 5)], "open": open,
	})
}

// handleImport is POST /api/live/import: it stores the rows that can be read.
// A fill the account has already is corrected, never doubled.
func (s *Service) handleImport(w http.ResponseWriter, r *http.Request) {
	ctx, uid := r.Context(), httpx.UserID(r.Context())
	in, file, err := s.readImport(w, r)
	if err == nil && len(file.fills) == 0 {
		err = bad("No row of the file could be read as a fill.")
	}
	var a row
	if err == nil {
		a, err = s.own(ctx, uid, in.AccountID, VenueImport, in.Label)
	}
	added := 0
	if err == nil {
		err = removed(pgx.BeginFunc(ctx, s.d.DB, func(tx pgx.Tx) error {
			var before, after int
			if err := tx.QueryRow(ctx, "select from live_accounts where id = $1 for no key update", a.ID).Scan(); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "select count(*) from live_fills where account_id = $1", a.ID).Scan(&before); err != nil {
				return err
			}
			if err := insertFills(ctx, tx, a, file.fills, `on conflict (account_id, ext_id) do update set symbol = excluded.symbol, qty = excluded.qty, price = excluded.price,
				fee = excluded.fee, fee_asset = excluded.fee_asset, realized_pnl = excluded.realized_pnl, position_side = excluded.position_side, maker = excluded.maker, at = excluded.at`); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "select count(*) from live_fills where account_id = $1", a.ID).Scan(&after); err != nil {
				return err
			}
			if after > maxFills {
				return &app.Conflict{Msg: fmt.Sprintf("An account holds %d fills at most. Import the newer ones into another account.", maxFills)}
			}
			added = after - before
			return nil
		}))
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	s.writeAccount(w, r, http.StatusOK, a.ID, map[string]any{"added": added, "known": len(file.fills) - added, "skipped": len(file.errors)})
}
