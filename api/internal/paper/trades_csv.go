package paper

import (
	"context"
	"encoding/csv"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// exportPage is how many trades the CSV export holds in memory at once.
const exportPage = 1000

// tradeColumns is the export's header row, named after Trade's JSON keys. It
// is part of the contract: add columns at the end.
var tradeColumns = []string{"createdAt", "symbol", "side", "qty", "price", "notional", "fee", "realizedPnl",
	"source", "note", "refKind", "refId", "refLabel", "id"}

// handleTradesCSV streams the caller's whole trade history, newest first. The
// pages are separate reads, so a slow download never holds a database
// connection; fills booked meanwhile are newer than the first page and left
// out. Once rows are out the status is sent, so a later failure drops the
// connection: a truncated file must not look complete.
func (e *Engine) handleTradesCSV(w http.ResponseWriter, r *http.Request) {
	ctx, user := r.Context(), httpx.UserID(r.Context())
	trades, next, err := e.tradesPage(ctx, user, "", exportPage, nil)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="foretrade-trades-`+time.Now().UTC().Format(time.DateOnly)+`.csv"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	rc, out := http.NewResponseController(w), csv.NewWriter(w)
	out.UseCRLF = true
	out.Write(tradeColumns)
	for newest := trades; ; {
		rc.SetWriteDeadline(time.Now().Add(30 * time.Second)) // per page: a stalled reader must not hold the handler
		for _, t := range trades {
			out.Write(tradeRecord(t))
		}
		if out.Flush(); out.Error() != nil {
			return // the reader is gone
		}
		if next == nil {
			return
		}
		rc.Flush()
		if trades, next, err = e.tradesPage(ctx, user, "", exportPage, next); err == nil && next == nil {
			err = e.stillBooked(ctx, user, newest[0].ID)
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.Error("trade export cut short", "err", err)
			}
			panic(http.ErrAbortHandler)
		}
	}
}

// stillBooked fails when the trade is gone: a reset during an export deleted
// the pages still to come, and the short history reads like a whole one.
func (e *Engine) stillBooked(ctx context.Context, userID, id string) error {
	var ok bool
	err := e.db.QueryRow(ctx, "select exists (select 1 from trades where id = $1 and user_id = $2)", id, userID).Scan(&ok)
	if err == nil && !ok {
		err = errors.New("the account was reset during the export")
	}
	return err
}

func tradeRecord(t Trade) []string {
	ref := TradeRef{}
	if t.Ref != nil {
		ref = *t.Ref
	}
	return []string{t.CreatedAt.UTC().Format(time.RFC3339Nano), t.Symbol, t.Side, csvNumber(t.Qty), csvNumber(t.Price),
		csvNumber(t.Notional), csvNumber(t.Fee), csvNumber(t.RealizedPnl), t.Source, csvText(t.Note), ref.Kind, ref.ID, csvText(ref.Label), t.ID}
}

// csvNumber is the shortest decimal that reads back as exactly x, never in
// exponent form.
func csvNumber(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// csvText keeps a free-text cell (written by a user or the AI) from running as a
// formula when a spreadsheet opens the file: one that starts like a formula,
// ASCII or full-width, gets a leading apostrophe (OWASP "CSV Injection").
// Numbers never pass through here, so a negative amount stays a number.
func csvText(s string) string {
	if strings.IndexAny(s, "=+-@\t\r\n＝＋－＠") == 0 {
		return "'" + s
	}
	return s
}
