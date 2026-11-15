package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/hkaur2525/feelio/internal/httpx"
)

// ipLimiter is a per-IP token bucket. It is per-instance (in memory); on Cloud
// Run the effective limit is multiplied by the instance count, which is
// acceptable as a brute-force speed bump (not a global quota).
type ipLimiter struct {
	mu      sync.Mutex
	burst   int
	every   time.Duration
	clients map[string]*clientLimiter
	last    time.Time
}

type clientLimiter struct {
	l    *rate.Limiter
	seen time.Time
}

// newIPLimiter allows burst requests, refilled at one per `everySeconds`.
func newIPLimiter(burst int, everySeconds int) *ipLimiter {
	return &ipLimiter{burst: burst, every: time.Duration(everySeconds) * time.Second, clients: map[string]*clientLimiter{}, last: time.Now()}
}

func (i *ipLimiter) allow(ip string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	now := time.Now()
	if now.Sub(i.last) > 5*time.Minute { // opportunistic cleanup
		for k, c := range i.clients {
			if now.Sub(c.seen) > 10*time.Minute {
				delete(i.clients, k)
			}
		}
		i.last = now
	}
	c, ok := i.clients[ip]
	if !ok {
		c = &clientLimiter{l: rate.NewLimiter(rate.Every(i.every), i.burst)}
		i.clients[ip] = c
	}
	c.seen = now
	return c.l.Allow()
}

func (a *API) rateLimit(l *ipLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !l.allow(clientIP(r, a.TrustProxy)) {
				w.Header().Set("Retry-After", "10")
				httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Please wait a moment and try again.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientIP returns the caller IP. Behind Cloud Run's front end, the rightmost
// X-Forwarded-For entry is the one appended by Google (client-supplied values
// appear to its left), so that is the one to trust.
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
