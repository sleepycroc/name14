package clock

import (
	"sync"
	"time"
)

type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}
type Ticker struct {
	C    <-chan time.Time
	Stop func()
}
type Real struct{}

func (Real) Now() time.Time                   { return time.Now().UTC() }
func (Real) NewTicker(d time.Duration) Ticker { t := time.NewTicker(d); return Ticker{t.C, t.Stop} }

type Fake struct {
	mu    sync.Mutex
	now   time.Time
	ticks map[chan time.Time]tick
}
type tick struct {
	next   time.Time
	period time.Duration
}

func NewFake(now time.Time) *Fake { return &Fake{now: now, ticks: make(map[chan time.Time]tick)} }
func (f *Fake) Now() time.Time    { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
func (f *Fake) NewTicker(d time.Duration) Ticker {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.ticks[c] = tick{f.now.Add(d), d}
	return Ticker{c, func() { f.mu.Lock(); defer f.mu.Unlock(); delete(f.ticks, c) }}
}

func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
	for c, t := range f.ticks {
		if !f.now.Before(t.next) {
			select {
			case c <- t.next:
			default:
			}
			t.next = f.now.Add(t.period - f.now.Sub(t.next)%t.period)
			f.ticks[c] = t
		}
	}
}
