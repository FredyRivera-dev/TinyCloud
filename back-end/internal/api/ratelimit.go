package api

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	limiterWindow        = 15 * time.Minute
	limiterMaxFailures   = 5
	limiterBaseLockout   = 30 * time.Second
	limiterMaxLockout    = 15 * time.Minute
	limiterMaxAttemptsIP = 30
	limiterSweepInterval = time.Minute
)

// rateLimiter is a process-local guard for the unauthenticated credential
// endpoints. Failed attempts are tracked per client IP and submitted
// identifier, and a separate bucket caps all attempts from one IP. Expired
// entries are evicted lazily on access, so no background goroutine is needed.
type rateLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	keys      map[string]*limiterKey
	ips       map[string]*limiterIP
	lastSweep time.Time
}

type limiterKey struct {
	failures    int
	windowStart time.Time
	lockedUntil time.Time
}

type limiterIP struct {
	attempts    int
	windowStart time.Time
}

func newRateLimiter() *rateLimiter {
	now := time.Now
	return &rateLimiter{
		now:       now,
		keys:      make(map[string]*limiterKey),
		ips:       make(map[string]*limiterIP),
		lastSweep: now(),
	}
}

func limiterKeyFor(ip, identifier string) string {
	return ip + "\x00" + identifier
}

// Allow reserves an attempt for ip/identifier. It returns false with the time
// to wait while the key is locked out or the IP budget is exhausted.
func (l *rateLimiter) Allow(ip, identifier string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)

	key := limiterKeyFor(ip, identifier)
	if entry := l.keys[key]; entry != nil {
		if now.Before(entry.lockedUntil) {
			return false, entry.lockedUntil.Sub(now)
		}
		if now.Sub(entry.windowStart) >= limiterWindow {
			delete(l.keys, key)
		}
	}

	ipEntry := l.ips[ip]
	if ipEntry == nil || now.Sub(ipEntry.windowStart) >= limiterWindow {
		ipEntry = &limiterIP{windowStart: now}
		l.ips[ip] = ipEntry
	}
	if ipEntry.attempts >= limiterMaxAttemptsIP {
		return false, ipEntry.windowStart.Add(limiterWindow).Sub(now)
	}
	ipEntry.attempts++
	return true, 0
}

// Fail records a failed attempt. Once the key reaches its failure budget the
// lockout doubles on each further failure, up to limiterMaxLockout.
func (l *rateLimiter) Fail(ip, identifier string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweepLocked(now)

	key := limiterKeyFor(ip, identifier)
	entry := l.keys[key]
	if entry == nil || now.Sub(entry.windowStart) >= limiterWindow {
		entry = &limiterKey{windowStart: now}
		l.keys[key] = entry
	}
	entry.failures++
	if entry.failures >= limiterMaxFailures {
		entry.lockedUntil = now.Add(lockoutFor(entry.failures - limiterMaxFailures + 1))
	}
}

// Success clears the failure state for ip/identifier.
func (l *rateLimiter) Success(ip, identifier string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, limiterKeyFor(ip, identifier))
}

// lockoutFor is the exponential backoff for the given consecutive strike:
// 30s, 1m, 2m, ... capped at 15m.
func lockoutFor(strikes int) time.Duration {
	if strikes < 1 {
		return 0
	}
	lockout := limiterBaseLockout
	for i := 1; i < strikes; i++ {
		if lockout >= limiterMaxLockout {
			return limiterMaxLockout
		}
		lockout *= 2
	}
	if lockout > limiterMaxLockout {
		return limiterMaxLockout
	}
	return lockout
}

// sweepLocked drops entries whose window has passed. It runs at most once per
// limiterSweepInterval so the maps stay bounded without a background ticker.
func (l *rateLimiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < limiterSweepInterval {
		return
	}
	l.lastSweep = now
	for key, entry := range l.keys {
		if now.Sub(entry.windowStart) >= limiterWindow && !now.Before(entry.lockedUntil) {
			delete(l.keys, key)
		}
	}
	for ip, entry := range l.ips {
		if now.Sub(entry.windowStart) >= limiterWindow {
			delete(l.ips, ip)
		}
	}
}

// clientIP is the address the limiter keys on. Only RemoteAddr is trusted; no
// proxy header is honored, so a client cannot spoof its way around the limits.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// writeRateLimited answers a throttled credential attempt with a generic
// message and the Retry-After the client should observe.
func writeRateLimited(w http.ResponseWriter, retryAfter time.Duration) {
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts, try again later")
}
