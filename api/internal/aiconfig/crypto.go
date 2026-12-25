package aiconfig

import "github.com/vincenttanjaya/Foretrade/api/internal/secretbox"

// errNoKey refuses to store a secret without SECRET_KEY; the text is shown to the admin.
var errNoKey = secretbox.ErrNoKey

// aad binds every sealed secret to this table.
const aad = "ai_settings"

// box seals this table's secrets under SECRET_KEY (package secretbox). A
// rotation (reseal) just tries both keys.
type box struct{ *secretbox.Box }

// newBox is nil when hexKey is not 32 bytes of hex: secrets then can't be
// saved, and stored ones can't be read.
func newBox(hexKey string) *box {
	if b := secretbox.New(hexKey); b != nil {
		return &box{b}
	}
	return nil
}

func (b *box) seal(plain []byte) ([]byte, error) {
	if b == nil {
		return nil, errNoKey
	}
	return b.Seal(plain, aad)
}

func (b *box) open(sealed []byte) ([]byte, error) {
	if b == nil {
		return nil, errNoKey
	}
	return b.Open(sealed, aad)
}

// hint is "…" and the last 4 characters of a secret of at least 16, else "".
func hint(secret string) string {
	if len(secret) < 16 {
		return ""
	}
	return "…" + secret[len(secret)-4:]
}
