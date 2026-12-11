// Package pow is a small self-hosted proof-of-work check against form spam,
// in the spirit of ALTCHA: the browser searches for a number n such that
// SHA-256(salt + n) equals a challenge. Humans never notice the second it
// takes; bulk spam gets expensive. No cookies, no third parties.
package pow

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"sync"
	"time"
)

// Challenge is sent to the browser.
type Challenge struct {
	Salt      string `json:"salt"`
	Challenge string `json:"challenge"`
	Max       int    `json:"max"`
	Expires   int64  `json:"expires"`
	Signature string `json:"signature"`
}

// Solution comes back in a hidden form field (base64 JSON).
type Solution struct {
	Challenge
	Number int `json:"number"`
}

// Checker issues and verifies challenges.
type Checker struct {
	key   []byte
	max   int
	ttl   time.Duration
	now   func() time.Time
	mu    sync.Mutex
	spent map[string]time.Time
}

// New creates a Checker. key must be secret and stable across restarts.
func New(key []byte, max int) *Checker {
	return &Checker{key: key, max: max, ttl: 20 * time.Minute, now: time.Now, spent: map[string]time.Time{}}
}

// Issue creates a challenge.
func (c *Checker) Issue() Challenge {
	saltBytes := make([]byte, 12)
	_, _ = rand.Read(saltBytes)
	salt := hex.EncodeToString(saltBytes)
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(c.max)))
	sum := sha256.Sum256([]byte(salt + strconv.FormatInt(n.Int64(), 10)))
	ch := Challenge{Salt: salt, Challenge: hex.EncodeToString(sum[:]), Max: c.max, Expires: c.now().Add(c.ttl).Unix()}
	ch.Signature = c.sign(ch)
	return ch
}

func (c *Checker) sign(ch Challenge) string {
	m := hmac.New(sha256.New, c.key)
	m.Write([]byte(ch.Salt + "|" + ch.Challenge + "|" + strconv.Itoa(ch.Max) + "|" + strconv.FormatInt(ch.Expires, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

// Errors from Verify.
var (
	ErrMissing = errors.New("spam check missing (is JavaScript enabled?)")
	ErrInvalid = errors.New("spam check failed")
	ErrExpired = errors.New("spam check expired, reload the page")
	ErrReused  = errors.New("spam check already used")
)

// Verify checks a solution from a form field. Each challenge works once.
func (c *Checker) Verify(field string) error {
	if field == "" {
		return ErrMissing
	}
	raw, err := base64.StdEncoding.DecodeString(field)
	if err != nil {
		return ErrInvalid
	}
	var s Solution
	if json.Unmarshal(raw, &s) != nil {
		return ErrInvalid
	}
	if !hmac.Equal([]byte(c.sign(s.Challenge)), []byte(s.Signature)) {
		return ErrInvalid
	}
	now := c.now()
	if now.Unix() > s.Expires {
		return ErrExpired
	}
	sum := sha256.Sum256([]byte(s.Salt + strconv.Itoa(s.Number)))
	if hex.EncodeToString(sum[:]) != s.Challenge.Challenge {
		return ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, exp := range c.spent {
		if now.After(exp) {
			delete(c.spent, k)
		}
	}
	if _, used := c.spent[s.Salt]; used {
		return ErrReused
	}
	c.spent[s.Salt] = time.Unix(s.Expires, 0)
	return nil
}
