package goredis

import (
	"context"
	"errors"
	"testing"

	"github.com/gopernicus/gopernicus/sdk/capabilities/events"
	"github.com/redis/go-redis/v9"
)

func TestWorkPoolDefaultsAndOption(t *testing.T) {
	for _, n := range []int{0, -1} {
		if got := NewWorkPool(n).workers; got != defaultWorkers {
			t.Fatalf("NewWorkPool(%d) workers = %d, want %d", n, got, defaultWorkers)
		}
	}
	if got := NewWorkPool(3).workers; got != 3 {
		t.Fatalf("NewWorkPool(3) workers = %d", got)
	}
	pool := NewWorkPool(2)
	b := newTestBus(t, WithWorkPool(pool), WithWorkPool(nil))
	if b.cfg.pool != nil {
		t.Fatal("WithWorkPool(nil) must restore the bus's own workers (last wins)")
	}
	b = newTestBus(t, WithWorkPool(pool))
	if b.cfg.pool != pool || b.cfg.Workers != defaultWorkers {
		t.Fatalf("pooled bus cfg = %+v", b.cfg)
	}
	if err := pool.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkPoolClosedRefusesSubscription(t *testing.T) {
	pool := NewWorkPool(1)
	if err := pool.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(context.Background()); err != nil {
		t.Fatalf("repeated Close = %v", err)
	}
	b := newTestBus(t, WithWorkPool(pool))
	b.rdb.AddHook(busCommandHook{run: func(_ context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "xgroup" {
			cmd.(*redis.StatusCmd).SetVal("OK")
			return nil
		}
		t.Errorf("unexpected command: %s", cmd.Name())
		return nil
	}})
	_, err := b.SubscribeTask(context.Background(), "topic", func(context.Context, events.Event) error { return nil })
	if !errors.Is(err, events.ErrClosed) {
		t.Fatalf("SubscribeTask on a closed pool = %v, want ErrClosed", err)
	}
	if b.workStarted || len(b.workSubs) != 0 || pool.started {
		t.Fatal("a refused subscription registered or started workers")
	}
}
