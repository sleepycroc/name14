package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func socketError(err error) {
	if err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("socket.disconnected", "error", err)
	}
}

// Accept writes its own HTTP errors. Preserve the handshake and hijacker on
// success, but replace diagnostic text and HTTP/2-invalid upgrade headers on failure.
type upgradeWriter struct {
	http.ResponseWriter
	rejected bool
}

func (w *upgradeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *upgradeWriter) WriteHeader(status int) {
	if status < 400 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.rejected = true
	w.Header().Del("Connection")
	w.Header().Del("Upgrade")
	failure(w.ResponseWriter, status, "bad_request")
}

func (w *upgradeWriter) Write(p []byte) (int, error) {
	if w.rejected {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	var since int64
	if value := r.URL.Query().Get("since"); value != "" {
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			failure(w, 400, "bad_request")
			return
		}
		since = n
	}
	c, err := websocket.Accept(&upgradeWriter{ResponseWriter: w}, r, nil)
	if err != nil {
		return
	}
	defer func() { socketError(c.CloseNow()) }()
	ctx := c.CloseRead(r.Context())
	err = s.stream(ctx, c, since)
	if errors.Is(err, registry.ErrExpired) || errors.Is(err, registry.ErrRevoked) {
		_, seq, boundsErr := s.Registry.Bounds(ctx)
		if boundsErr == nil {
			socketError(send(ctx, c, registry.Control("revoked", seq)))
		}
		socketError(c.Close(4401, "revoked"))
		return
	}
	if err != nil && ctx.Err() == nil {
		socketError(c.Close(websocket.StatusInternalError, "stream unavailable"))
	}
}

func send(ctx context.Context, c *websocket.Conn, e registry.Event) error {
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return wsjson.Write(deadline, c, e)
}

func (s *Server) stream(ctx context.Context, c *websocket.Conn, since int64) error {
	id := DeviceID(ctx)
	tick := s.Clock.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		// The registry's change channel is the socket registration. A revoke
		// either precedes this check or closes the channel we just acquired.
		wake := s.Registry.Changes()
		if err := s.Auth.WithActive(ctx, id, func() error { return nil }); err != nil {
			return err
		}
		first, last, err := s.Registry.Bounds(ctx)
		if err != nil {
			return err
		}
		var batch []registry.Event
		if since < first {
			batch = []registry.Event{registry.Control("resync", last)}
		} else {
			batch, err = s.Registry.Since(ctx, since)
			if err != nil {
				return err
			}
		}
		for _, event := range batch {
			if err := s.Auth.WithActive(ctx, id, func() error { return send(ctx, c, event) }); err != nil {
				return err
			}
			since = event.Seq
		}
		if len(batch) > 0 {
			select {
			case <-tick.C:
			default:
				continue
			}
		} else {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wake:
				continue
			case <-tick.C:
			}
		}
		// Only count a live phone; a half-open TCP connection is not activity.
		ping, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = c.Ping(ping)
		cancel()
		if err != nil {
			return err
		}
		if err = s.Auth.Heartbeat(ctx, id); err != nil {
			return err
		}
	}
}
