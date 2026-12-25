package market

import (
	"net/http"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// FuturesOff is the state of a server whose operator turned Binance's stock
// perps off; the others are FuturesStatus's.
const FuturesOff = "off"

// VenueRowOf is a venue row of an instrument that is priced elsewhere too.
type VenueRowOf struct {
	Of       string `json:"of"`     // "NVDA"
	Symbol   string `json:"symbol"` // "NVDA@BINANCE"
	Contract string `json:"contract"`
}

// VenueStatus is one optional price venue in GET /api/market/venues.
type VenueStatus struct {
	Venue   string       `json:"venue"` // as in Asset.venue
	Name    string       `json:"name"`
	State   string       `json:"state"`
	Message string       `json:"message"` // a sentence for the user; "" when there is nothing to say
	Since   *time.Time   `json:"since"`
	RetryAt *time.Time   `json:"retryAt"`
	Only    int          `json:"only"` // stocks and funds priced nowhere else here
	Also    []VenueRowOf `json:"also"`
}

// Venues says how the optional price venues are doing.
func (c *Client) Venues() []VenueStatus {
	v := VenueStatus{Venue: BinanceFuturesVenue, Name: AssetInfo{Venue: BinanceFuturesVenue}.VenueName(), State: FuturesOff,
		Message: "Binance's stock perps are turned off on this server.", Also: []VenueRowOf{}}
	if c.Futures == nil {
		return []VenueStatus{v}
	}
	s := c.Futures.Status()
	if v.State, v.Message, v.RetryAt = s.State, s.Message, s.RetryAt; !s.Since.IsZero() {
		v.Since = &s.Since
	}
	now := time.Now()
	for _, f := range FuturesInstruments() {
		switch of := f.Of(); {
		case !f.current(now):
		case of == "":
			v.Only++
		default:
			v.Also = append(v.Also, VenueRowOf{of, f.Symbol, f.Contract.Contract})
		}
	}
	return []VenueStatus{v}
}

func (c *Client) handleVenues(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"venues": c.Venues()})
}
