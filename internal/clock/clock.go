// Package clock provides the time source used by domain code. Production code
// uses Real; tests use Fake so they can control time.
package clock

import (
	"sync"
	"time"
)

// Clock tells the current time.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}

// Real is the wall clock.
type Real struct{}

// Now returns the current wall-clock time.
func (Real) Now() time.Time { return time.Now() }

// Fake is a clock that only moves when told to. It is safe for concurrent use.
type Fake struct {
	mu      sync.Mutex
	now     time.Time
	tickers map[*fakeTicker]struct{}
}

// NewFake returns a Fake clock set to t.
func NewFake(t time.Time) *Fake { return &Fake{now: t, tickers: make(map[*fakeTicker]struct{})} }

// Now returns the fake current time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Set moves the clock to t.
func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(t)
}

// Advance moves the clock forward by d.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(f.now.Add(d))
}

// Ticker delivers periodic clock notifications.
type Ticker interface {
	Ticks() <-chan time.Time
	Stop()
}

type realTicker struct{ *time.Ticker }

func (t realTicker) Ticks() <-chan time.Time { return t.C }

func (Real) NewTicker(interval time.Duration) Ticker {
	return realTicker{time.NewTicker(interval)}
}

type fakeTicker struct {
	clock    *Fake
	ticks    chan time.Time
	next     time.Time
	interval time.Duration
}

func (f *Fake) NewTicker(interval time.Duration) Ticker {
	if interval <= 0 {
		panic("ticker interval must be positive")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTicker{clock: f, ticks: make(chan time.Time, 1), next: f.now.Add(interval), interval: interval}
	f.tickers[t] = struct{}{}
	return t
}

func (t *fakeTicker) Ticks() <-chan time.Time { return t.ticks }

func (t *fakeTicker) Stop() {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	delete(t.clock.tickers, t)
}

func (f *Fake) set(t time.Time) {
	f.now = t
	for ticker := range f.tickers {
		if t.Before(ticker.next) {
			continue
		}
		tick := t.Add(-t.Sub(ticker.next) % ticker.interval)
		ticker.next = tick.Add(ticker.interval)
		select {
		case ticker.ticks <- tick:
		default:
		}
	}
}
