package adapter

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/chat"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/dock"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/stdio"
)

// watches keeps one `api watch` running per dori-dock profile.
type watches struct {
	client *dock.Client
	conn   *stdio.Conn
	mapper *chat.Mapper
	timing Timing
	log    *slog.Logger

	// refresh asks run to read the profiles now.
	refresh chan struct{}

	// Only run changes active; mu lets noticed read it.
	mu     sync.Mutex
	active map[string]*watch
}

type watch struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (w *watch) stop() {
	w.cancel()
	<-w.done
}

func newWatches(client *dock.Client, conn *stdio.Conn, mapper *chat.Mapper, timing Timing, log *slog.Logger) *watches {
	return &watches{
		client: client, conn: conn, mapper: mapper, timing: timing, log: log,
		refresh: make(chan struct{}, 1), active: map[string]*watch{},
	}
}

// noticed reads the profiles early when the daemon uses a space that has no watch yet.
func (w *watches) noticed(space string) {
	w.mu.Lock()
	_, watched := w.active[space]
	w.mu.Unlock()
	if watched {
		return
	}
	select {
	case w.refresh <- struct{}{}:
	default: // A read is already requested.
	}
}

// run matches the watches to the profiles until ctx is cancelled, then stops them all.
func (w *watches) run(ctx context.Context) {
	defer w.match(ctx, nil)
	retry := backoff{timing: w.timing}
	for {
		wait := w.timing.Refresh
		profiles, err := w.client.Profiles(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			wait = min(retry.next(), w.timing.Refresh)
			w.log.Warn("could not read the profiles", "retry_in", wait, "err", err)
		} else {
			retry.reset()
			w.match(ctx, profiles)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-w.refresh:
		case <-timer.C:
		}
		timer.Stop()
	}
}

func (w *watches) match(ctx context.Context, profiles []dock.Profile) {
	wanted := make(map[string]bool, len(profiles))
	for _, profile := range profiles {
		wanted[profile.ID] = true
	}
	var removed []*watch
	w.mu.Lock()
	for space, current := range w.active {
		if !wanted[space] {
			removed = append(removed, current)
			delete(w.active, space)
		}
	}
	for space := range wanted {
		if w.active[space] == nil {
			w.active[space] = w.start(ctx, space)
		}
	}
	w.mu.Unlock()
	for _, old := range removed {
		old.stop()
	}
}

func (w *watches) start(ctx context.Context, space string) *watch {
	ctx, cancel := context.WithCancel(ctx)
	started := &watch{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(started.done)
		w.keepWatching(ctx, space)
	}()
	return started
}

func (w *watches) keepWatching(ctx context.Context, space string) {
	retry := backoff{timing: w.timing}
	for {
		began := time.Now()
		err := w.client.Watch(ctx, space, func(event dock.Event) { w.forward(ctx, space, event) })
		if ctx.Err() != nil {
			return
		}
		if time.Since(began) > w.timing.MaxBackoff {
			retry.reset()
		}
		wait := retry.next()
		w.log.Warn("restarting a stopped watch", "space", space, "retry_in", wait, "err", err)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (w *watches) forward(ctx context.Context, space string, event dock.Event) {
	var payload any
	switch event.Name {
	case dock.Ready:
		payload = struct{}{}
	case dock.ThreadChanged:
		w.importFiles(ctx, space, event.Thread.ID)
		payload = threadPayload{chat.Thread(event.Thread)}
	case dock.ThreadDone:
		payload = threadPayload{chat.Thread(event.Thread)}
	default: // dori-dock may add events within API version 1.
		return
	}
	if ctx.Err() != nil {
		return
	}
	public, err := chat.Public(stdio.Event{Event: string(event.Name), Space: space, Payload: payload})
	if err != nil {
		w.log.Error("could not encode event", "err", err)
		return
	}
	if err := w.conn.Emit(public); err != nil {
		w.log.Error("could not send an event", "event", event.Name, "space", space, "err", err)
	}
}

type threadPayload struct {
	Thread chat.Thread `json:"thread"`
}

// importFiles stores a changed thread's new files before anything can move or delete them.
// A failure does not hold back the event: threads.get imports whatever is still missing.
func (w *watches) importFiles(ctx context.Context, space, thread string) {
	history, err := w.client.Messages(ctx, space, thread, dock.Page{})
	if err == nil {
		ctx = context.WithValue(ctx, watchSource{}, watchSource{space, thread})
		_, err = w.mapper.Messages(ctx, space, history.Messages)
	}
	if err != nil && ctx.Err() == nil {
		w.log.Warn("could not import a changed thread's files", "space", space, "thread", thread, "err", err)
	}
}

// backoff doubles the wait from MinBackoff up to MaxBackoff.
type backoff struct {
	timing Timing
	last   time.Duration
}

func (b *backoff) next() time.Duration {
	b.last = min(max(b.last*2, b.timing.MinBackoff), b.timing.MaxBackoff)
	return b.last
}

func (b *backoff) reset() { b.last = 0 }
