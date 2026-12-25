package secretbox

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

const (
	keyA = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	keyB = "ff0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
)

// A secret opens only under its key and only in its own place; after a
// rotation the previous key still opens it and says so.
func TestKeys(t *testing.T) {
	old := Keys{Current: New(keyA)}
	sealed, err := old.Seal([]byte("123:token"), "telegram:alice")
	if err != nil || bytes.Contains(sealed, []byte("token")) {
		t.Fatalf("seal: %v", err)
	}
	if _, _, err := old.Open(sealed, "telegram:bob"); err == nil {
		t.Fatal("moved to another user's row, it still opened")
	}
	if plain, stale, err := old.Open(sealed, "telegram:alice"); err != nil || stale || string(plain) != "123:token" {
		t.Fatalf("round trip: %q %v %v", plain, stale, err)
	}
	if plain, stale, err := (Keys{Current: New(keyB), Previous: New(keyA)}).Open(sealed, "telegram:alice"); err != nil || !stale || string(plain) != "123:token" {
		t.Fatalf("rotated: %q %v %v", plain, stale, err)
	}
	if _, _, err := (Keys{Current: New(keyB)}).Open(sealed, "telegram:alice"); err == nil {
		t.Fatal("another key opened it")
	}
	none := Keys{Current: New(keyA[:62])}
	if _, err := none.Seal([]byte("x"), ""); !errors.Is(err, ErrNoKey) || none.Ready() || !strings.Contains(err.Error(), "SECRET_KEY is not set") {
		t.Fatalf("no key: %v", err)
	}
	if _, _, err := none.Open(sealed, "telegram:alice"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key open: %v", err)
	}
	if _, _, err := old.Open([]byte("short"), ""); err == nil {
		t.Fatal("short input")
	}
}
