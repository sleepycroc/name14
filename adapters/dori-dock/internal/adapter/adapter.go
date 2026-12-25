// Package adapter connects dori-dock to the daemon through the chat@1 contract.
package adapter

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/chat"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/dock"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/stdio"
)

const hostCallTimeout = 30 * time.Second

type watchSource struct{ space, thread string }

// Timing controls how the adapter keeps its watches in line with dori-dock.
type Timing struct {
	// Refresh is how often the profiles are read again.
	Refresh time.Duration
	// MinBackoff and MaxBackoff bound the wait before a failed watch or profile read is retried.
	MinBackoff, MaxBackoff time.Duration
}

var DefaultTiming = Timing{Refresh: 60 * time.Second, MinBackoff: time.Second, MaxBackoff: 30 * time.Second}

type adapter struct {
	client  *dock.Client
	conn    *stdio.Conn
	mapper  *chat.Mapper
	watches *watches
}

// Run serves the daemon until its input ends or ctx is cancelled.
func Run(ctx context.Context, in io.Reader, out io.Writer, client *dock.Client, timing Timing, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	conn := stdio.New(in, out, log)
	mapper := chat.NewMapper(func(ctx context.Context, path string) (chat.Blob, error) {
		ctx, cancel := context.WithTimeout(ctx, hostCallTimeout)
		defer cancel()
		var blob chat.Blob
		params := map[string]string{"path": path}
		if watch, ok := ctx.Value(watchSource{}).(watchSource); ok {
			params["space"], params["thread"] = watch.space, watch.thread
		} else {
			params["callId"] = stdio.RequestID(ctx)
		}
		err := conn.Call(ctx, "blobs.importPath", params, &blob)
		return blob, err
	}, log)
	a := &adapter{client: client, conn: conn, mapper: mapper, watches: newWatches(client, conn, mapper, timing, log)}

	var background sync.WaitGroup
	defer background.Wait()
	defer cancel()
	background.Go(func() { a.watches.run(ctx) })
	return conn.Serve(ctx, a.handle)
}
