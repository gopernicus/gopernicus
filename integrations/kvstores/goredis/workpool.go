package goredis

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gopernicus/gopernicus/sdk/capabilities/events"
)

// WorkPool is a fixed set of task workers that several buses share. Without
// one, each bus that subscribes to tasks starts its own workers (WithWorkers),
// so a host with one bus per consumer group holds buses × workers blocking
// Redis reads, and as many concurrent handlers, however little work arrives.
// A bus given WithWorkPool starts no task workers of its own: the pool's
// workers rotate over every subscribed topic of every attached bus, one
// reclaim-then-read turn at a time, exactly as a bus's own worker rotates over
// its topics. So the pool's size bounds, across all of its buses, the
// concurrent task handlers and the task reads in flight (each read is one
// Redis connection of the bus's client while it runs).
//
// The trade-off is shared head-of-line blocking. A worker running a handler
// serves no other bus until the handler returns or its HandlerTimeout cancels
// it, so if every worker is inside a slow or hung handler at once, task
// delivery stalls for every attached bus until one finishes (at most the
// handler timeout, for handlers that honour cancellation). A handler that
// ignores cancellation holds its worker for as long as it runs. Size the pool
// for the handlers that may be slow at the same time, or keep a bus whose
// handlers can hang on its own workers.
//
// The same holds for Redis: if the server behind one attached bus stalls, a
// worker's turn on that bus can block for up to 5s (the operation timeout,
// then a short pause), delaying every other bus. Keep buses on different Redis
// deployments on separate pools.
//
// With more than one stream to serve, a worker's fresh read blocks at most
// 100ms before it moves on, so an idle stream is visited about every
// streams ÷ workers × 100ms; a pool of n workers delivers at most n entries at
// once. Reclaim, backoff, dead-lettering and the delivery policy are each
// bus's own and behave as without a pool.
//
// Turns are shared per topic, not per bus: a bus with more topics gets
// proportionally more of the pool. While the pool serves a single stream, a
// worker's read blocks for the bus's full BlockTimeout, so a bus that attaches
// during that read waits until it returns (once, at most BlockTimeout).
//
// Buses on one pool may use different clients, groups and prefixes. Close
// every bus before closing its pool: closing the pool stops task reads for the
// buses still attached, and their later SubscribeTask calls return
// events.ErrClosed.
type WorkPool struct {
	workers int
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	done    chan struct{}

	mu      sync.Mutex
	closed  bool
	started bool
	buses   []*Bus
}

// NewWorkPool returns a pool of the given number of task workers. Nonpositive
// uses 4. Workers start with the first attached bus's first SubscribeTask.
func NewWorkPool(workers int) *WorkPool {
	if workers <= 0 {
		workers = defaultWorkers
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &WorkPool{workers: workers, ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

// attach adds b to the rotation, starting the workers on first use. The bus
// calls it holding its own lock, so the pool never takes a bus lock while
// holding its own.
func (p *WorkPool) attach(b *Bus) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return events.ErrClosed
	}
	if !slices.Contains(p.buses, b) {
		p.buses = append(p.buses, b)
	}
	if !p.started {
		p.started = true
		for worker := range p.workers {
			p.wg.Add(1)
			go p.run(worker)
		}
	}
	return nil
}

// detach removes a closing bus from the rotation.
func (p *WorkPool) detach(b *Bus) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.buses = slices.DeleteFunc(p.buses, func(other *Bus) bool { return other == b })
}

// poolSource is one topic of one attached bus.
type poolSource struct {
	bus   *Bus
	topic string
}

// sources lists every active topic of every attached bus, buses in attach
// order and each bus's topics sorted.
func (p *WorkPool) sources() []poolSource {
	p.mu.Lock()
	buses := slices.Clone(p.buses)
	p.mu.Unlock()
	var out []poolSource
	for _, b := range buses {
		for _, topic := range b.activeTopics() {
			out = append(out, poolSource{bus: b, topic: topic})
		}
	}
	return out
}

func (p *WorkPool) run(worker int) {
	defer p.wg.Done()
	cursors := make(map[poolSource]string)
	next := worker
	for p.ctx.Err() == nil {
		sources := p.sources()
		for source := range cursors {
			if !slices.Contains(sources, source) {
				delete(cursors, source)
			}
		}
		if len(sources) == 0 {
			p.pause()
			continue
		}
		source := sources[next%len(sources)]
		next = (next + 1) % len(sources)
		b := source.bus
		if !b.enterWork() {
			continue
		}
		consumer := fmt.Sprintf("%s-%d", b.consumerName, worker)
		cursors[source] = b.consumeStep(consumer, source.topic, cursors[source], len(sources) > 1)
		b.wg.Done()
	}
}

func (p *WorkPool) pause() {
	select {
	case <-p.ctx.Done():
	case <-time.After(idlePoll):
	}
}

// Close stops the workers and waits, with ctx, for each to finish its current
// turn, including any handler it is running. Close the attached buses first:
// their Close cancels in-flight reads and handlers, so the pool's Close then
// returns promptly. Closing the pool first only stops the workers' loops: it
// waits for in-flight reads (up to BlockTimeout) and running handlers, which
// use their bus's context. Repeated and concurrent calls wait on the same
// completion.
func (p *WorkPool) Close(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.cancel()
		go func() {
			p.wg.Wait()
			p.mu.Lock()
			p.buses = nil
			p.mu.Unlock()
			close(p.done)
		}()
	}
	p.mu.Unlock()
	select {
	case <-p.done:
		return nil
	default:
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enterWork admits one pooled worker turn on b, counted in b's wait group so
// b.Close waits for it, unless b is closing.
func (b *Bus) enterWork() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.wg.Add(1)
	return true
}
