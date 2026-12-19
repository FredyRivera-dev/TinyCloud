package api

import (
	"sync"
	"testing"
	"time"
)

func newTestLimiter(now *time.Time) *rateLimiter {
	l := newRateLimiter()
	l.now = func() time.Time { return *now }
	l.lastSweep = *now
	return l
}

func mustAllow(t *testing.T, l *rateLimiter, ip, identifier string) {
	t.Helper()
	allowed, retry := l.Allow(ip, identifier)
	if !allowed {
		t.Fatalf("Allow(%q, %q) denied for %v", ip, identifier, retry)
	}
}

func TestRateLimiterLocksOutAfterFailureBudget(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newTestLimiter(&now)

	for i := 0; i < limiterMaxFailures; i++ {
		mustAllow(t, l, "10.0.0.1", "ada")
		l.Fail("10.0.0.1", "ada")
	}

	allowed, retry := l.Allow("10.0.0.1", "ada")
	if allowed {
		t.Fatal("attempt should be locked out after the failure budget")
	}
	if retry != limiterBaseLockout {
		t.Fatalf("retry after = %v, want %v", retry, limiterBaseLockout)
	}

	// The lockout expires; another failure doubles the next one.
	now = now.Add(limiterBaseLockout)
	mustAllow(t, l, "10.0.0.1", "ada")
	l.Fail("10.0.0.1", "ada")
	allowed, retry = l.Allow("10.0.0.1", "ada")
	if allowed {
		t.Fatal("attempt should be locked out again")
	}
	if retry != 2*limiterBaseLockout {
		t.Fatalf("backoff = %v, want %v", retry, 2*limiterBaseLockout)
	}
}

func TestRateLimiterLockoutIsCapped(t *testing.T) {
	if got := lockoutFor(100); got != limiterMaxLockout {
		t.Fatalf("lockoutFor(100) = %v, want %v", got, limiterMaxLockout)
	}
}

func TestRateLimiterWindowExpiresFailures(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newTestLimiter(&now)

	for i := 0; i < limiterMaxFailures-1; i++ {
		mustAllow(t, l, "10.0.0.2", "grace")
		l.Fail("10.0.0.2", "grace")
	}

	now = now.Add(limiterWindow)
	for i := 0; i < limiterMaxFailures-1; i++ {
		mustAllow(t, l, "10.0.0.2", "grace")
		l.Fail("10.0.0.2", "grace")
	}
	mustAllow(t, l, "10.0.0.2", "grace")
}

func TestRateLimiterSuccessResets(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newTestLimiter(&now)

	for i := 0; i < limiterMaxFailures; i++ {
		mustAllow(t, l, "10.0.0.3", "linus")
		l.Fail("10.0.0.3", "linus")
	}
	if allowed, _ := l.Allow("10.0.0.3", "linus"); allowed {
		t.Fatal("attempt should be locked out")
	}

	l.Success("10.0.0.3", "linus")
	mustAllow(t, l, "10.0.0.3", "linus")
}

func TestRateLimiterKeysAreIsolated(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newTestLimiter(&now)

	for i := 0; i < limiterMaxFailures; i++ {
		mustAllow(t, l, "10.0.0.4", "ada")
		l.Fail("10.0.0.4", "ada")
	}
	if allowed, _ := l.Allow("10.0.0.4", "ada"); allowed {
		t.Fatal("ada should be locked out")
	}
	// Another identifier from the same IP and the same identifier from another
	// IP are unaffected.
	mustAllow(t, l, "10.0.0.4", "grace")
	mustAllow(t, l, "10.0.0.5", "ada")
}

func TestRateLimiterCapsAttemptsPerIP(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	l := newTestLimiter(&now)

	for i := 0; i < limiterMaxAttemptsIP; i++ {
		mustAllow(t, l, "10.0.0.6", "user")
	}
	allowed, retry := l.Allow("10.0.0.6", "another")
	if allowed {
		t.Fatal("IP budget should be exhausted")
	}
	if retry <= 0 {
		t.Fatalf("retry after = %v, want a positive window remainder", retry)
	}

	now = now.Add(limiterWindow)
	mustAllow(t, l, "10.0.0.6", "another")
}

func TestRateLimiterIsConcurrencySafe(t *testing.T) {
	l := newRateLimiter()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if allowed, _ := l.Allow("10.0.0.7", "ada"); allowed {
					l.Fail("10.0.0.7", "ada")
				}
				l.Success("10.0.0.7", "ada")
				_, _ = l.Allow("10.0.0.8", "grace")
			}
		}()
	}
	wg.Wait()
}
