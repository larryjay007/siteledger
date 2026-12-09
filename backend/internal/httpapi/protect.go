package httpapi

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// withSecurityHeaders adds the headers that stop browsers from guessing content types or leaking
// the page address to other sites. It deliberately does not forbid framing: the review page shows
// a stored PDF from this server inside a frame on the front end's own address.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// A limit says: at most Max requests of one kind from one visitor within Window.
type limit struct {
	Max    int
	Window time.Duration
}

// rateLimits are the ceilings on what one visitor may do. The service has no logins, so without them
// one script could fill the file storage or use up the free reading quota (a small number of
// requests a day) for everyone.
//
//	writes:    anything that changes data (POST, PUT, DELETE)
//	expensive: uploading a document or asking for one to be read, which spends the reading quota
type rateLimits struct {
	Writes    []limit
	Expensive []limit
}

var defaultRateLimits = rateLimits{
	Writes:    []limit{{Max: 240, Window: time.Minute}},
	Expensive: []limit{{Max: 16, Window: time.Hour}, {Max: 40, Window: 24 * time.Hour}},
}

// limiter remembers recent request times per visitor and kind, in memory only. It is reset when the
// service restarts, which is acceptable for a guard against runaway scripts rather than a quota system.
type limiter struct {
	mu     sync.Mutex
	rules  rateLimits
	now    func() time.Time
	events map[string][]time.Time
}

func newLimiter(rules rateLimits, now func() time.Time) *limiter {
	return &limiter{rules: rules, now: now, events: map[string][]time.Time{}}
}

// allow records the request and reports whether it is within every limit that applies. When it is
// not, the second result says how long until the visitor may try again.
func (l *limiter) allow(client string, expensive, write bool) (bool, time.Duration) {
	if !expensive && !write {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	type check struct {
		key string
		limit
	}
	var checks []check
	if write {
		for i, lim := range l.rules.Writes {
			checks = append(checks, check{"w" + strconv.Itoa(i) + "|" + client, lim})
		}
	}
	if expensive {
		for i, lim := range l.rules.Expensive {
			checks = append(checks, check{"x" + strconv.Itoa(i) + "|" + client, lim})
		}
	}
	// First pass: would any limit be exceeded? Nothing is recorded for a refused request.
	for _, c := range checks {
		recent := keepSince(l.events[c.key], now.Add(-c.Window))
		l.events[c.key] = recent
		if len(recent) >= c.Max {
			return false, recent[0].Add(c.Window).Sub(now)
		}
	}
	for _, c := range checks {
		l.events[c.key] = append(l.events[c.key], now)
	}
	if len(l.events) > 20000 { // forget visitors who have gone quiet, so memory stays bounded
		longest := 24 * time.Hour
		for k, ts := range l.events {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > longest {
				delete(l.events, k)
			}
		}
	}
	return true, 0
}

func keepSince(ts []time.Time, cutoff time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(cutoff) {
		i++
	}
	return ts[i:]
}

// isExpensive is true for the requests that spend the reading quota, and for copying the demo, which
// stores a copy of every file in it.
func isExpensive(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// api/projects/{id}/documents            (upload)
	// api/projects/{id}/copy                 (make a copy of the demo)
	// api/projects/{id}/documents/{id}/extract (read again)
	if len(parts) == 4 && parts[0] == "api" && parts[1] == "projects" && (parts[3] == "documents" || parts[3] == "copy") {
		return true
	}
	if len(parts) == 6 && parts[0] == "api" && parts[1] == "projects" && parts[3] == "documents" && parts[5] == "extract" {
		return true
	}
	// api/projects/{id}/discrepancies/{id}/investigations (start an investigation: up to six model calls)
	return len(parts) == 6 && parts[0] == "api" && parts[1] == "projects" && parts[3] == "discrepancies" && parts[5] == "investigations"
}

// clientAddress is who the request is from. In production every request arrives through the
// hosting platform's proxy, which puts the visitor's address in CF-Connecting-IP; elsewhere
// (local runs, tests) the connection's own address is used.
func clientAddress(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func withRateLimit(l *limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodDelete
		ok, wait := l.allow(clientAddress(r), isExpensive(r), write)
		if !ok {
			secs := int(wait.Seconds()) + 1
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			writeError(w, http.StatusTooManyRequests, "That is more than this free demo allows from one visitor for now. Please try again in "+waitText(wait)+".")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func waitText(d time.Duration) string {
	switch {
	case d < 90*time.Second:
		return "a minute"
	case d < 90*time.Minute:
		return strconv.Itoa(int(d.Minutes())+1) + " minutes"
	default:
		return strconv.Itoa(int(d.Hours())+1) + " hours"
	}
}
