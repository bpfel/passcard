package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ttlMap is a small in-memory map whose entries expire. Used for WebAuthn
// ceremonies and one-time grants, which must not outlive a few minutes.
type ttlMap[V any] struct {
	mu  sync.Mutex
	ttl time.Duration
	m   map[string]ttlEntry[V]
}

type ttlEntry[V any] struct {
	v   V
	exp time.Time
}

func newTTLMap[V any](ttl time.Duration) *ttlMap[V] {
	return &ttlMap[V]{ttl: ttl, m: map[string]ttlEntry[V]{}}
}

func (t *ttlMap[V]) put(k string, v V) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for key, e := range t.m { // cheap sweep: these maps stay tiny
		if now.After(e.exp) {
			delete(t.m, key)
		}
	}
	t.m[k] = ttlEntry[V]{v, now.Add(t.ttl)}
}

// take returns and removes the entry: every value here is single-use.
func (t *ttlMap[V]) take(k string) (V, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[k]
	delete(t.m, k)
	if !ok || time.Now().After(e.exp) {
		var zero V
		return zero, false
	}
	return e.v, true
}

func (t *ttlMap[V]) peek(k string) (V, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[k]
	if !ok || time.Now().After(e.exp) {
		var zero V
		return zero, false
	}
	return e.v, true
}

// maxBuckets bounds a limiter's memory.
const maxBuckets = 10000

// limiter is a per-key token bucket.
type limiter struct {
	mu    sync.Mutex
	rate  float64 // tokens per second
	burst float64
	m     map[string]*bucket
	swept time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(perMinute float64, burst int) *limiter {
	return &limiter{rate: perMinute / 60, burst: float64(burst), m: map[string]*bucket{}}
}

// drop forgets the keys whose bucket is full again.
func (l *limiter) drop(now time.Time) {
	for k, b := range l.m {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.m, k)
		}
	}
}

// sweep is drop for the hourly clean-up, so that addresses don't linger.
func (l *limiter) sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop(time.Now())
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.m[key]
	if !ok && len(l.m) >= maxBuckets {
		// Under a flood from many addresses: drop full buckets (they are as good
		// as new), now and then. Newcomers that still find no room share one.
		if now.Sub(l.swept) > 10*time.Second {
			l.swept = now
			l.drop(now)
		}
		if len(l.m) >= maxBuckets {
			key = "overflow"
			b, ok = l.m[key]
		}
	}
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.m[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// proxyHeader carries the shared secret from the reverse proxy.
const proxyHeader = "X-Passcard-Proxy"

// clientIP is the visitor's address: the last entry of X-Forwarded-For, which
// the reverse proxy adds, if the request came through that proxy; else the
// address the connection came from.
//
// With PASSCARD_PROXY_SECRET set, a request came through the proxy if it
// carries the secret in X-Passcard-Proxy, wherever it connects from, so
// changes to Docker's networks don't matter. Without it, X-Forwarded-For is
// trusted from loopback and private addresses, which in Docker is anything on
// the host. A forwarded address that is not trusted is logged once, so a proxy
// that lost its header line shows up in the log.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return host
	}
	trusted := false
	if secret := s.cfg.ProxySecret; secret != "" {
		trusted = subtle.ConstantTimeCompare([]byte(r.Header.Get(proxyHeader)), []byte(secret)) == 1
	} else if ip := net.ParseIP(host); ip != nil {
		trusted = ip.IsLoopback() || ip.IsPrivate()
	}
	if !trusted {
		s.untrustedXFF.Do(func() {
			s.log.Warn("X-Forwarded-For ignored: the request did not come through the configured proxy (check the proxy's header_up line and PASSCARD_PROXY_SECRET); rate limits now count by connecting address", "from", host)
		})
		return host
	}
	parts := strings.Split(xff, ",")
	if p := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); p != nil {
		return p.String()
	}
	return host
}

// rateKey is the address to rate-limit by. One IPv6 customer has a whole /64
// network, so all of it counts as one.
func (s *Server) rateKey(r *http.Request) string {
	host := s.clientIP(r)
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String()
	}
	return host
}

// sameOrigin guards state-changing requests against cross-site forgery.
func (s *Server) sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == s.cfg.Origin()
	}
	// Browsers always send Origin on POST; Sec-Fetch-Site covers the rest.
	return r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// cookieName adds the __Host- prefix when cookies can be Secure.
func (s *Server) cookieName(name string) string {
	if s.cfg.Secure() {
		return "__Host-" + name
	}
	return name
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, maxAge time.Duration, sameSite http.SameSite) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(name),
		Value:    value,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   s.cfg.Secure(),
		SameSite: sameSite,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(name), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.Secure()})
}

func (s *Server) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(s.cookieName(name))
	if err != nil {
		return ""
	}
	return c.Value
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
