package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Code + ": " + e.Message }

type frame struct {
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
	Event   string          `json:"event,omitempty"`
	Space   string          `json:"space,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Each process owns a separate pending set. A late reply cannot complete a
// request on a restarted process, even if both use the same wire id.
type connection struct {
	ctx      context.Context
	out      chan frame
	mu       sync.Mutex
	next     uint64
	pending  map[string]pendingCall
	manifest Manifest
}

type pendingCall struct {
	reply  chan frame
	access *importScope
}

func (c *connection) write(w io.Writer) error {
	enc := json.NewEncoder(w)
	for {
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case f := <-c.out:
			if err := enc.Encode(f); err != nil {
				return err
			}
		}
	}
}

func (c *connection) resolve(f frame) {
	c.mu.Lock()
	reply := c.pending[f.ID].reply
	delete(c.pending, f.ID)
	c.mu.Unlock()
	if reply != nil {
		reply <- f
	}
}

var errOffline = errors.New("adapter unavailable")

func (a *adapter) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	timeout := 30 * time.Second
	if method == "threads.send" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := a.current.Load()
	if c == nil {
		return nil, errOffline
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	reply := make(chan frame, 1)
	pending := pendingCall{reply: reply}
	if p, ok := params.(getParams); ok && method == "threads.get" {
		pending.access = c.manifest.scope(ctx, p)
	}
	c.mu.Lock()
	c.next++
	id := strconv.FormatUint(c.next, 10)
	c.pending[id] = pending
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, id); c.mu.Unlock() }()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, errOffline
	case c.out <- frame{ID: id, Method: method, Params: raw}:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.ctx.Done():
		return nil, errOffline
	case f := <-reply:
		if f.Error != nil {
			return nil, f.Error
		}
		if len(f.Result) == 0 || f.Result[0] != '{' {
			return nil, fmt.Errorf("invalid %s response", method)
		}
		return f.Result, nil
	}
}

func (c *connection) importFile(store *blobs.Store, f frame, workers *sync.WaitGroup) {
	// ImportPath is synchronous. Reserve time for the reply before the adapter's
	// 30s deadline, and still join any slow filesystem work before closing the DB.
	result := make(chan frame, 1)
	ctx, cancel := context.WithTimeout(c.ctx, 29*time.Second)
	defer cancel()
	workers.Go(func() { result <- c.importReply(ctx, store, f) })
	var reply frame
	select {
	case <-c.ctx.Done():
		return
	case reply = <-result:
	case <-ctx.Done():
		reply = frame{ID: f.ID, Error: &rpcError{"app_error", "import timed out"}}
	}
	select {
	case <-c.ctx.Done():
	case c.out <- reply:
	}
}

func (c *connection) importReply(ctx context.Context, store *blobs.Store, f frame) frame {
	var params importParams
	reply := frame{ID: f.ID}
	if f.Method != "blobs.importPath" || json.Unmarshal(f.Params, &params) != nil {
		reply.Error = &rpcError{"bad_request", "invalid file request"}
	} else {
		blob, err := c.importAllowed(ctx, store, params)
		if err == nil {
			blob.Name = norm.NFC.String(blob.Name)
			reply.Result, err = json.Marshal(blob)
		}
		if err != nil {
			reply.Error = &rpcError{"app_error", "file import refused"}
		}
	}
	return reply
}
