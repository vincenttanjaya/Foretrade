package httpx

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"
	"uuid"
)

// Cursor is where a page of a newest-first list ended: its last row's time,
// and that row's id to break ties. It is a position, never a permission: a
// query using one still filters by owner.
type Cursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

// Encode is the opaque nextCursor clients send back as ?before=; nil (no
// older rows) stays nil, JSON null.
func (c *Cursor) Encode() *string {
	if c == nil {
		return nil
	}
	b, _ := json.Marshal(Cursor{c.At.UTC(), c.ID})
	return new(base64.RawURLEncoding.EncodeToString(b))
}

// Before reads the request's ?before= cursor: nil when there is none, false
// when it is not one Encode wrote.
func Before(r *http.Request) (*Cursor, bool) {
	raw := r.URL.Query().Get("before")
	if raw == "" {
		return nil, true
	}
	if len(raw) > 256 {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, false
	}
	var c Cursor
	if json.Unmarshal(b, &c) != nil || c.At.IsZero() || len(c.ID) != 36 {
		return nil, false
	}
	if _, err := uuid.Parse(c.ID); err != nil {
		return nil, false
	}
	return &c, true
}
