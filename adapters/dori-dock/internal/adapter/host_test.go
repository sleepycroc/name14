package adapter_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/dock"
)

const (
	schemaDir = "../../../../proto/v1/"
	// deadline only stops a broken test from hanging.
	deadline = 20 * time.Second
)

type object = map[string]any

// host plays the daemon's side of the stdio protocol and checks every line the adapter writes
// against the proto schemas.
type host struct {
	t      *testing.T
	in     io.WriteCloser
	events chan object
	schema func(name string) *jsonschema.Schema

	mu       sync.Mutex
	nextID   int
	calls    map[string]pendingCall
	importer func(path string) (object, object)
	imported []string
}

type pendingCall struct {
	method string
	reply  chan object
}

var resultSchemas = map[string]string{
	"spaces.list":      "chat-spaces-list-result",
	"threads.list":     "chat-threads-list-result",
	"threads.get":      "chat-threads-get-result",
	"threads.send":     "chat-threads-send-result",
	"threads.markSeen": "chat-threads-mark-seen-result",
}

func newHost(t *testing.T, in io.WriteCloser, out io.Reader) *host {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	h := &host{
		t: t, in: in, events: make(chan object, 64), calls: map[string]pendingCall{}, importer: storeFile,
		schema: func(name string) *jsonschema.Schema { return compiler.MustCompile(schemaDir + name + ".schema.json") },
	}
	go h.read(out)
	return h
}

// startAdapter runs the adapter in this process against fake and waits until it watches the golden profile.
func startAdapter(t *testing.T, fake *fakeDock, timing adapter.Timing) (*host, *fakeWatch) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, hostIn := io.Pipe()
	hostOut, out := io.Pipe()
	h := newHost(t, hostIn, hostOut)
	stopped := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	go func() {
		stopped <- adapter.Run(t.Context(), in, out, dock.NewClient(binary), timing, log)
	}()
	t.Cleanup(func() {
		hostIn.Close()
		if err := receive(t, stopped, "the adapter to stop"); err != nil {
			t.Errorf("adapter stopped with %v", err)
		}
	})
	return h, receive(t, fake.watches, "the first watch")
}

func (h *host) read(out io.Reader) {
	lines := bufio.NewReader(out)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return
		}
		message, err := jsonschema.UnmarshalJSON(bytes.NewReader(line))
		if err != nil {
			h.t.Errorf("adapter wrote %q: %v", line, err)
			continue
		}
		fields, _ := message.(object)
		switch {
		case fields["method"] != nil:
			h.validate("adapter-host-request", message)
			h.answerImport(fields)
		case fields["event"] != nil:
			h.validate("adapter-event", message)
			h.events <- fields
		default:
			h.validate("adapter-rpc-response", message)
			id, _ := fields["id"].(string)
			h.mu.Lock()
			call, ok := h.calls[id]
			delete(h.calls, id)
			h.mu.Unlock()
			if !ok {
				h.t.Errorf("response to no call: %s", line)
				continue
			}
			if result, ok := fields["result"]; ok {
				h.validate(resultSchemas[call.method], result)
			}
			call.reply <- fields
		}
	}
}

func (h *host) validate(schema string, message any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.schema(schema).Validate(message); err != nil {
		h.t.Errorf("message does not match %s: %v", schema, err)
	}
}

func (h *host) answerImport(request object) {
	path, _ := request["params"].(object)["path"].(string)
	h.mu.Lock()
	h.imported = append(h.imported, path)
	importer := h.importer
	h.mu.Unlock()
	// Off the read loop, so an importer that waits does not block other messages.
	go func() {
		blob, failure := importer(path)
		response := object{"id": request["id"], "result": blob}
		if failure != nil {
			response = object{"id": request["id"], "error": failure}
		}
		h.send(response)
	}()
}

func (h *host) setImporter(importer func(path string) (blob, failure object)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.importer = importer
}

func (h *host) importedPaths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.imported...)
}

func (h *host) send(message any) {
	line, err := json.Marshal(message)
	if err != nil {
		h.t.Errorf("encode %v: %v", message, err)
		return
	}
	h.sendLine(string(line))
}

func (h *host) sendLine(line string) {
	if _, err := io.WriteString(h.in, line+"\n"); err != nil {
		h.t.Errorf("write to the adapter: %v", err)
	}
}

// start sends a call and returns where its response arrives.
func (h *host) start(method string, params any) <-chan object {
	reply := make(chan object, 1)
	h.mu.Lock()
	h.nextID++
	id := "h" + strconv.Itoa(h.nextID)
	h.calls[id] = pendingCall{method, reply}
	h.mu.Unlock()
	h.send(object{"id": id, "method": method, "params": params})
	return reply
}

func (h *host) result(method string, params any) object {
	h.t.Helper()
	response := receive(h.t, h.start(method, params), method)
	result, ok := response["result"].(object)
	if !ok {
		h.t.Fatalf("%s failed: %v", method, response["error"])
	}
	return result
}

func (h *host) errorCode(method string, params any) any {
	h.t.Helper()
	response := receive(h.t, h.start(method, params), method)
	failure, ok := response["error"].(object)
	if !ok {
		h.t.Fatalf("%s succeeded: %v", method, response["result"])
	}
	return failure["code"]
}

// storeFile is an importer that hashes the real file.
func storeFile(path string) (blob, failure object) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, object{"code": "not_found", "message": err.Error()}
	}
	sum := sha256.Sum256(data)
	return object{
		"sha256": hex.EncodeToString(sum[:]), "size": len(data),
		"name": filepath.Base(path), "mime": "application/octet-stream",
	}, nil
}

func receive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	select {
	case value := <-from:
		return value
	case <-ctx.Done():
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// requireJSON compares got with the JSON text want.
func requireJSON(t *testing.T, got any, want string) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := canonical(t, string(encoded)), canonical(t, want); a != b {
		t.Errorf("got  %s\nwant %s", a, b)
	}
}

func canonical(t *testing.T, text string) string {
	t.Helper()
	var value any
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&value); err != nil {
		t.Fatalf("parse %s: %v", text, err)
	}
	return fmt.Sprint(marshal(t, value))
}

func marshal(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
