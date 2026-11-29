package goredis

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopernicus/gopernicus/sdk/capabilities/events"
	"github.com/gopernicus/gopernicus/sdk/capabilities/events/eventstest"
	"github.com/redis/go-redis/v9"
)

// newLivePool returns a pool closed after every bus the test makes later
// (cleanups run last-in, first-out).
func newLivePool(t *testing.T, workers int) *WorkPool {
	t.Helper()
	pool := NewWorkPool(workers)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pool.Close(ctx); err != nil {
			t.Errorf("WorkPool.Close: %v", err)
		}
	})
	return pool
}

// The task contract holds for buses served by one shared pool.
func TestWorkPoolLiveTaskConformance(t *testing.T) {
	eventstest.RunTask(t, func(t *testing.T, policy events.DeliveryPolicy) func() eventstest.TaskPeer {
		rdb, _, opts := liveBusClient(t)
		pool := newLivePool(t, 4)
		opts = append(opts, WithRetryAfter(eventstest.TaskHandlerTimeout+50*time.Millisecond), WithWorkPolicy(policy), WithWorkPool(pool))
		return func() eventstest.TaskPeer { return newLiveBus(t, rdb, opts) }
	})
}

// inflightHook counts the task-path commands a client has in flight and keeps
// the peak. Connection setup commands (HELLO, CLIENT) run inside the command
// that dialed, so they are not counted.
type inflightHook struct {
	now, peak *atomic.Int64
}

func (h inflightHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h inflightHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h inflightHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		switch cmd.Name() {
		case "xreadgroup", "xautoclaim", "xpending", "xclaim", "xack", "evalsha", "eval":
		default:
			return next(ctx, cmd)
		}
		raisePeak(h.peak, h.now.Add(1))
		defer h.now.Add(-1)
		return next(ctx, cmd)
	}
}

func raisePeak(peak *atomic.Int64, n int64) {
	for {
		old := peak.Load()
		if n <= old || peak.CompareAndSwap(old, n) {
			return
		}
	}
}

// boundScenario subscribes buses listeners, one consumer group and topic each,
// on a client of their own, idles them, then publishes one entry per topic
// with every handler held. It returns the peak handlers running at once and
// the peak commands in flight on the listeners' client.
func boundScenario(t *testing.T, listeners int, listenerOpts ...BusOption) (handlers, commands int64) {
	t.Helper()
	rdb, ctx, opts := liveBusClient(t)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := redis.NewClient(&redis.Options{Addr: rdb.Options().Addr})
	t.Cleanup(func() { _ = client.Close() })
	var cmdNow, cmdPeak atomic.Int64
	client.AddHook(inflightHook{now: &cmdNow, peak: &cmdPeak})
	// A long BLOCK keeps each idle reader's connection busy, so the peak
	// commands in flight count the readers.
	opts = append(opts, WithHandlerTimeout(5*time.Second), WithRetryAfter(10*time.Second), WithBlockTimeout(2*time.Second))
	var running, peak atomic.Int64
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	delivered := make(chan string, listeners)
	for i := range listeners {
		b := newLiveBus(t, client, append(append(opts, WithConsumerGroup(fmt.Sprintf("listener-%d", i))), listenerOpts...))
		if _, err := b.SubscribeTask(ctx, fmt.Sprintf("topic-%d", i), func(_ context.Context, event events.Event) error {
			raisePeak(&peak, running.Add(1))
			defer running.Add(-1)
			<-release
			delivered <- event.Type()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(releaseAll) // before the buses' Close, which waits for held handlers
	// Subscription setup runs beside the first readers; measure from here.
	cmdPeak.Store(cmdNow.Load())
	time.Sleep(300 * time.Millisecond)
	idle := cmdPeak.Load()
	publisher := newLiveBus(t, rdb, opts)
	for i := range listeners {
		if err := publisher.Publish(ctx, events.NewBaseEvent(fmt.Sprintf("topic-%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	waitBusCondition(t, ctx, "handlers to fill", func() bool { return running.Load() >= min(peakFor(listenerOpts, listeners), int64(listeners)) })
	time.Sleep(300 * time.Millisecond) // a pool that admits more would show it here
	handlers = peak.Load()
	releaseAll()
	seen := make(map[string]bool)
	for len(seen) < listeners {
		select {
		case topic := <-delivered:
			seen[topic] = true
		case <-ctx.Done():
			t.Fatalf("delivered %d of %d topics: %v", len(seen), listeners, seen)
		}
	}
	t.Logf("idle peak commands %d, overall peak commands %d, peak handlers %d", idle, cmdPeak.Load(), handlers)
	return handlers, cmdPeak.Load()
}

// peakFor is the handlers expected to run at once: the pool's size, or every
// listener without one.
func peakFor(opts []BusOption, listeners int) int64 {
	var cfg busConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.pool != nil {
		return int64(cfg.pool.workers)
	}
	return int64(listeners * max(cfg.Workers, 1))
}

func TestWorkPoolLiveBoundsHandlersAndReadsAcrossBuses(t *testing.T) {
	t.Run("shared pool", func(t *testing.T) {
		pool := newLivePool(t, 2)
		handlers, commands := boundScenario(t, 5, WithWorkers(2), WithWorkPool(pool))
		if handlers != 2 || commands > 2 {
			t.Fatalf("5 buses on a pool of 2: peak handlers %d, peak commands in flight %d; want 2 and at most 2", handlers, commands)
		}
	})
	t.Run("default per-bus workers unchanged", func(t *testing.T) {
		handlers, commands := boundScenario(t, 3, WithWorkers(2))
		if handlers != 3 || commands < 6 {
			// Each bus runs its own 2 workers: 6 blocking reads while idle,
			// and every bus's entry handled at once.
			t.Fatalf("3 buses × 2 own workers: peak handlers %d, peak commands in flight %d; want 3 and at least 6", handlers, commands)
		}
	})
}

// Every entry on every bus is delivered, failed deliveries are reclaimed with
// their attempt numbers, and an exhausted entry is dead-lettered exactly once,
// while several buses share a pool smaller than their topic count.
func TestWorkPoolLiveDeliversReclaimsAndDeadLetters(t *testing.T) {
	rdb, ctx, opts := liveBusClient(t)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool := newLivePool(t, 2)
	const perTopic = 4
	type key struct{ topic, id string }
	var mu sync.Mutex
	succeeded := make(map[key]int) // attempt that succeeded
	failedOnce := make(map[key]bool)
	poisonCalls := make(map[string]int)
	var deadLettered atomic.Int64
	var buses []*Bus
	for i := range 3 {
		b := newLiveBus(t, rdb, append(opts, WithConsumerGroup(fmt.Sprintf("good-%d", i)), WithWorkPool(pool),
			WithWorkPolicy(events.DeliveryPolicy{MaxDeliveries: 3, HandlerTimeout: 50 * time.Millisecond})))
		buses = append(buses, b)
		for _, topic := range []string{fmt.Sprintf("a-%d", i), fmt.Sprintf("b-%d", i)} {
			if _, err := b.SubscribeTask(ctx, topic, func(ctx context.Context, event events.Event) error {
				k := key{topic, event.(events.RemoteEvent).Record.EventID}
				mu.Lock()
				defer mu.Unlock()
				// Odd entries fail their first delivery, so reclaim must find them.
				if k.id[len(k.id)-1]%2 == 1 && !failedOnce[k] {
					failedOnce[k] = true
					return errors.New("first delivery fails")
				}
				if _, dup := succeeded[k]; !dup {
					succeeded[k] = events.DeliveryAttempt(ctx)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	poison := newLiveBus(t, rdb, append(opts, WithConsumerGroup("poison"), WithWorkPool(pool),
		WithWorkPolicy(events.DeliveryPolicy{MaxDeliveries: 2, HandlerTimeout: 50 * time.Millisecond,
			OnDeadLetter: func(context.Context, events.DeadLetter) { deadLettered.Add(1) }})))
	if _, err := poison.SubscribeTask(ctx, "poison", func(_ context.Context, event events.Event) error {
		mu.Lock()
		poisonCalls[event.(events.RemoteEvent).Record.EventID]++
		mu.Unlock()
		return errors.New("always fails")
	}); err != nil {
		t.Fatal(err)
	}
	publisher := newLiveBus(t, rdb, opts)
	topics := []string{"poison"}
	for i := range 3 {
		topics = append(topics, fmt.Sprintf("a-%d", i), fmt.Sprintf("b-%d", i))
	}
	for _, topic := range topics {
		for n := range perTopic {
			record := events.Record{EventID: fmt.Sprintf("%s-%d", topic, n), Type: topic}
			if err := publisher.Publish(ctx, record.Event()); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitBusCondition(t, ctx, "every entry delivered or dead-lettered", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(succeeded) == 6*perTopic && deadLettered.Load() == perTopic
	})
	time.Sleep(400 * time.Millisecond) // anything left to retry or dead-letter twice shows up here
	mu.Lock()
	defer mu.Unlock()
	for k, attempt := range succeeded {
		want := 1
		if failedOnce[k] {
			want = 2
		}
		if attempt != want {
			t.Errorf("%v succeeded on attempt %d, want %d", k, attempt, want)
		}
	}
	for n := range perTopic {
		if id := fmt.Sprintf("poison-%d", n); poisonCalls[id] != 2 {
			t.Errorf("%s handled %d times, want 2 (MaxDeliveries)", id, poisonCalls[id])
		}
	}
	if got := deadLettered.Load(); got != perTopic {
		t.Errorf("dead letters reported %d, want %d", got, perTopic)
	}
	if got := liveDeadLetterCount(t, ctx, poison, "poison"); got != perTopic {
		t.Errorf("dead-letter stream holds %d, want %d", got, perTopic)
	}
	for i, b := range buses {
		for _, topic := range []string{fmt.Sprintf("a-%d", i), fmt.Sprintf("b-%d", i)} {
			stats, err := b.BacklogStats(ctx, topic)
			if err != nil || stats.Pending != 0 || stats.DeadLetters != 0 {
				t.Errorf("%s backlog = %+v, %v; want nothing pending or dead", topic, stats, err)
			}
		}
	}
}

// Closing one pooled bus waits for its running handler and leaves the entry
// pending, while the pool keeps serving the other bus; the pool then closes
// promptly and refuses new subscriptions.
func TestWorkPoolLiveBusCloseDrainsWhilePoolServesOthers(t *testing.T) {
	rdb, ctx, opts := liveBusClient(t)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool := newLivePool(t, 2)
	opts = append(opts, WithHandlerTimeout(5*time.Second), WithRetryAfter(10*time.Second), WithWorkPool(pool))
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHandler)
	slow := newLiveBus(t, rdb, append(opts, WithConsumerGroup("slow")))
	if _, err := slow.SubscribeTask(ctx, "slow", func(context.Context, events.Event) error {
		close(entered)
		<-release // ignores cancellation, so Close must wait for it
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	other := newLiveBus(t, rdb, append(opts, WithConsumerGroup("other")))
	delivered := make(chan string, 4)
	if _, err := other.SubscribeTask(ctx, "other", func(_ context.Context, event events.Event) error {
		delivered <- event.(events.RemoteEvent).Record.EventID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	publisher := newLiveBus(t, rdb, opts[:len(opts)-1])
	if err := publisher.Publish(ctx, events.NewBaseEvent("slow")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	closeCtx, cancelClose := context.WithTimeout(ctx, 20*time.Millisecond)
	if err := slow.Close(closeCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close returned before the pooled handler finished: %v", err)
	}
	cancelClose()
	publishAndReceive := func(id string) {
		t.Helper()
		if err := publisher.Publish(ctx, (events.Record{EventID: id, Type: "other"}).Event()); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-delivered:
			if got != id {
				t.Fatalf("delivered %q, want %q", got, id)
			}
		case <-ctx.Done():
			t.Fatalf("%s: the pool stopped serving the other bus: %v", id, ctx.Err())
		}
	}
	publishAndReceive("while-closing")
	releaseHandler()
	if err := slow.Close(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := rdb.XPending(ctx, slow.cfg.StreamPrefix+"slow", "slow").Result()
	if err != nil || pending.Count != 1 {
		t.Fatalf("shutdown must leave the entry pending: %+v, %v", pending, err)
	}
	pool.mu.Lock()
	kept := slices.Contains(pool.buses, slow)
	pool.mu.Unlock()
	if kept {
		t.Fatal("a closed bus stayed attached to the pool")
	}
	publishAndReceive("after-close")
	if err := other.Close(ctx); err != nil {
		t.Fatal(err)
	}
	closeCtx, cancelClose = context.WithTimeout(ctx, time.Second)
	defer cancelClose()
	if err := pool.Close(closeCtx); err != nil {
		t.Fatalf("pool Close after its buses: %v", err)
	}
	late := newLiveBus(t, rdb, append(opts, WithConsumerGroup("late")))
	if _, err := late.SubscribeTask(ctx, "late", func(context.Context, events.Event) error { return nil }); !errors.Is(err, events.ErrClosed) {
		t.Fatalf("SubscribeTask on a closed pool = %v, want ErrClosed", err)
	}
	if late.workStarted || len(late.workSubs) != 0 {
		t.Fatal("a refused subscription stayed registered")
	}
}

// Closing the pool waits for the handler a worker is running.
func TestWorkPoolLiveCloseWaitsForRunningHandler(t *testing.T) {
	rdb, ctx, opts := liveBusClient(t)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool := newLivePool(t, 1)
	opts = append(opts, WithHandlerTimeout(5*time.Second), WithRetryAfter(10*time.Second))
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHandler)
	b := newLiveBus(t, rdb, append(opts, WithWorkPool(pool)))
	var finished atomic.Bool
	if _, err := b.SubscribeTask(ctx, "topic", func(context.Context, events.Event) error {
		close(entered)
		<-release
		finished.Store(true)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := newLiveBus(t, rdb, opts).Publish(ctx, events.NewBaseEvent("topic")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for range 2 {
		closeCtx, cancelClose := context.WithTimeout(ctx, 20*time.Millisecond)
		if err := pool.Close(closeCtx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("pool Close returned before the running handler finished: %v", err)
		}
		cancelClose()
	}
	releaseHandler()
	if err := pool.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if !finished.Load() {
		t.Fatal("pool Close returned while the handler was running")
	}
}
