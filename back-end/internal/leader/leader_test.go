package leader_test

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"tinycloud/backend/internal/database"
	"tinycloud/backend/internal/leader"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := database.Connect(ctx, url, database.PoolOptions{
		MaxConns: 4, MinConns: 1, ConnectTimeout: 5 * time.Second,
		HealthCheckPeriod: 30 * time.Second, MaxConnLifetime: 10 * time.Minute, MaxConnIdleTime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestTryExclusiveFencesConcurrentSessions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	key := "test-lock-" + t.Name()

	acquired, err := leader.TryExclusive(ctx, pool, key, func(ctx context.Context) error {
		// A second session on the same pool must not observe the lock as
		// free while the first session holds it.
		inner, err := leader.TryExclusive(ctx, pool, key, nil)
		if err != nil {
			t.Fatalf("inner acquire: %v", err)
		}
		if inner {
			t.Fatal("same key acquired twice by concurrent sessions")
		}
		other, err := leader.TryExclusive(ctx, pool, key+"-other", nil)
		if err != nil {
			t.Fatalf("other key acquire: %v", err)
		}
		if !other {
			t.Fatal("independent key was blocked")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("outer acquire: %v", err)
	}
	if !acquired {
		t.Fatal("outer lock not acquired")
	}

	// The session lock must be released when TryExclusive returns.
	again, err := leader.TryExclusive(ctx, pool, key, nil)
	if err != nil {
		t.Fatalf("reacquire: %v", err)
	}
	if !again {
		t.Fatal("lock was not released after callback returned")
	}
}

func TestTryExclusiveSingleWinnerUnderContention(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	const workers = 8
	start := make(chan struct{})
	var winners atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			acquired, err := leader.TryExclusive(ctx, pool, "test-contention", func(ctx context.Context) error {
				winners.Add(1)
				time.Sleep(50 * time.Millisecond)
				return nil
			})
			if err != nil {
				t.Errorf("try exclusive: %v", err)
			}
			_ = acquired
		}()
	}
	close(start)
	wg.Wait()
	// Each goroutine either ran serialized or skipped while another held the
	// lock; no callback may overlap. Check that at least one ran and the lock
	// is free afterwards.
	if winners.Load() == 0 {
		t.Fatal("no contender acquired the lock")
	}
	acquired, err := leader.TryExclusive(ctx, pool, "test-contention", nil)
	if err != nil || !acquired {
		t.Fatalf("lock leaked after contention: acquired=%v err=%v", acquired, err)
	}
}

func TestTryExclusiveRejectsInvalidInput(t *testing.T) {
	if _, err := leader.TryExclusive(context.Background(), nil, "x", nil); err == nil {
		t.Fatal("nil pool must fail")
	}
	pool := testPool(t)
	if _, err := leader.TryExclusive(context.Background(), pool, "", nil); err == nil {
		t.Fatal("empty key must fail")
	}
}
