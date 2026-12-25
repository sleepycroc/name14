// Package stdio speaks the adapter side of the daemon's NDJSON protocol (proto/README.md, "Adapter stdio").
package stdio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
)

// Code is an error code of the wire contract.
type Code string

const (
	BadRequest Code = "bad_request"
	NotFound   Code = "not_found"
	AppError   Code = "app_error"
)

// Error is a failure as it travels on the wire, in either direction.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// Handler answers one request. An error that is not an *Error is reported as app_error.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

type requestID struct{}

// RequestID links a nested host call to the daemon request being answered.
// A watch runs independently of any incoming request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestID{}).(string)
	return id
}

// Conn multiplexes requests, responses and events over one pair of streams.
type Conn struct {
	in  *bufio.Reader
	log *slog.Logger

	writeMu sync.Mutex
	out     io.Writer

	mu      sync.Mutex
	nextID  uint64
	pending map[string]chan incoming
}

func New(in io.Reader, out io.Writer, log *slog.Logger) *Conn {
	return &Conn{in: bufio.NewReader(in), out: out, log: log, pending: map[string]chan incoming{}}
}

type incoming struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
}

type request struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type success struct {
	ID     string `json:"id"`
	Result any    `json:"result"`
}

type failure struct {
	ID    string `json:"id"`
	Error *Error `json:"error"`
}

type Event struct {
	Event   string `json:"event"`
	Space   string `json:"space"`
	Payload any    `json:"payload"`
}

// Serve reads messages until the input ends or ctx is cancelled, running each request in its own goroutine.
// It returns once those goroutines have stopped.
func (c *Conn) Serve(ctx context.Context, handle Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	var handlers sync.WaitGroup
	defer handlers.Wait()
	defer cancel()

	lines := make(chan []byte)
	ended := make(chan error, 1)
	go func() { ended <- c.readLines(ctx, lines) }()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-ended:
			return err
		case line := <-lines:
			var message incoming
			if err := json.Unmarshal(line, &message); err != nil {
				c.log.Warn("ignored malformed input line", "err", err)
				continue
			}
			if message.Method == "" {
				c.resolve(message)
				continue
			}
			handlers.Go(func() { c.answer(ctx, handle, message) })
		}
	}
}

func (c *Conn) readLines(ctx context.Context, lines chan<- []byte) error {
	for {
		line, err := c.in.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			select {
			case lines <- line:
			case <-ctx.Done():
				return nil
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
	}
}

func (c *Conn) answer(ctx context.Context, handle Handler, message incoming) {
	result, err := handle(context.WithValue(ctx, requestID{}, message.ID), message.Method, message.Params)
	var reply any = success{ID: message.ID, Result: result}
	if err != nil {
		var wire *Error
		if !errors.As(err, &wire) {
			wire = &Error{Code: AppError, Message: err.Error()}
		}
		reply = failure{ID: message.ID, Error: wire}
	}
	if err := c.write(reply); err != nil {
		c.log.Error("could not answer the daemon", "method", message.Method, "err", err)
	}
}

func (c *Conn) resolve(message incoming) {
	c.mu.Lock()
	reply, ok := c.pending[message.ID]
	delete(c.pending, message.ID)
	c.mu.Unlock()
	if !ok {
		c.log.Warn("ignored a response to no pending call", "id", message.ID)
		return
	}
	reply <- message
}

// Call sends a request to the daemon and decodes its result. A failure the daemon reports is an *Error.
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	reply := make(chan incoming, 1)
	c.mu.Lock()
	c.nextID++
	id := "a" + strconv.FormatUint(c.nextID, 10)
	c.pending[id] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	if err := c.write(request{ID: id, Method: method, Params: params}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("call %s: %w", method, ctx.Err())
	case message := <-reply:
		if message.Error != nil {
			return message.Error
		}
		if err := json.Unmarshal(message.Result, result); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
		return nil
	}
}

// Emit sends an unsolicited event.
func (c *Conn) Emit(event any) error {
	return c.write(event)
}

func (c *Conn) write(message any) error {
	line, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode message: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.out.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("write stdout: %w", err)
	}
	return nil
}
