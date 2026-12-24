package pow

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

func solve(ch Challenge) string {
	for n := 0; n <= ch.Max; n++ {
		sum := sha256.Sum256([]byte(ch.Salt + strconv.Itoa(n)))
		if hex.EncodeToString(sum[:]) == ch.Challenge {
			b, _ := json.Marshal(Solution{Challenge: ch, Number: n})
			return base64.StdEncoding.EncodeToString(b)
		}
	}
	return ""
}

func TestPoW(t *testing.T) {
	c := New([]byte("k"), 2000)
	ch := c.Issue()
	sol := solve(ch)
	if sol == "" {
		t.Fatal("unsolvable")
	}
	if err := c.Verify(sol); err != nil {
		t.Fatal(err)
	}
	if err := c.Verify(sol); err != ErrReused {
		t.Fatalf("reuse: %v", err)
	}
	if err := c.Verify(""); err != ErrMissing {
		t.Fatal(err)
	}
	// Tampering with max or salt breaks the signature.
	ch2 := c.Issue()
	ch2.Max = 1
	if err := c.Verify(solve(c.Issue())[:10] + "x"); err == nil {
		t.Fatal("garbage accepted")
	}
	b, _ := json.Marshal(Solution{Challenge: ch2, Number: 0})
	if err := c.Verify(base64.StdEncoding.EncodeToString(b)); err != ErrInvalid {
		t.Fatalf("tampered: %v", err)
	}
	// Other key: invalid.
	if err := New([]byte("other"), 2000).Verify(solve(c.Issue())); err != ErrInvalid {
		t.Fatalf("other key: %v", err)
	}
	// Expired.
	c.now = func() time.Time { return time.Now().Add(-time.Hour) }
	old := solve(c.Issue())
	c.now = time.Now
	if err := c.Verify(old); err != ErrExpired {
		t.Fatalf("expired: %v", err)
	}
}
