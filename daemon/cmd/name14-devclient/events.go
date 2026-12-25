package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"

	"github.com/coder/websocket"
)

func (c client) events(o options, stdout io.Writer) (result error) {
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, c.Base+"events?since="+strconv.FormatInt(o.since, 10), &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: c.transport(), CheckRedirect: noRedirect},
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.Session.Token}},
	})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return apiError("events", resp)
		}
		return err
	}
	// CloseNow skips the closing handshake: a one-shot reader has nothing left to agree on.
	defer func() {
		if err := conn.CloseNow(); err != nil && result == nil && !errors.Is(err, net.ErrClosed) {
			result = err
		}
	}()
	conn.SetReadLimit(1 << 20)
	for n := range o.count {
		_, frame, err := conn.Read(ctx)
		if err != nil {
			return fmt.Errorf("events: received %d of %d: %w", n, o.count, err)
		}
		if err = printJSON(stdout, frame); err != nil {
			return err
		}
	}
	return nil
}
