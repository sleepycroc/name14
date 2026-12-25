package admin_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/sleepycroc/name14/daemon/internal/admin"
	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

// Capture both directions before decoding can hide omitted or extra fields.
type recordingListener struct {
	net.Listener
	completed chan *exchange
}

type exchange struct {
	net.Conn
	request, response bytes.Buffer
	completed         chan *exchange
}

func (l recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &exchange{Conn: c, completed: l.completed}, nil
}

func (e *exchange) Read(p []byte) (int, error) {
	n, err := e.Conn.Read(p)
	e.request.Write(p[:n])
	return n, err
}

func (e *exchange) Write(p []byte) (int, error) {
	n, err := e.Conn.Write(p)
	e.response.Write(p[:n])
	return n, err
}

func (e *exchange) Close() error {
	err := e.Conn.Close()
	e.completed <- e
	return err
}

func TestAdminSocketMatchesSchemas(t *testing.T) {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	compiler.AssertContent()
	validate := func(name string) func(*testing.T, *bytes.Buffer) {
		schema, err := compiler.Compile("../../../proto/v1/admin-rpc-" + name + ".schema.json")
		if err != nil {
			t.Fatal(err)
		}
		return func(t *testing.T, b *bytes.Buffer) {
			t.Helper()
			value, err := jsonschema.UnmarshalJSON(b)
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(value); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	request, response := validate("request"), validate("response")
	// Keep the Unix socket path short on macOS.
	t.Chdir(t.TempDir())
	c := clock.Real{}
	db, err := registry.Open(t.Context(), ".", c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DB().Close(); err != nil {
			t.Error(err)
		}
	})
	service := pairing.Service{Clock: c, Registry: db, Host: pairing.Host{Name: "Mac", Hosts: []string{"100.64.0.1"}, Port: 7414}}
	s := server.New(service, auth.New(db, auth.Config{Clock: c}), false)
	socket, err := admin.Listen(".")
	if err != nil {
		t.Fatal(err)
	}
	l := recordingListener{socket, make(chan *exchange, 1)}
	done := make(chan error, 1)
	go func() { done <- admin.Serve(t.Context(), l, s) }()
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
		if err := <-done; !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	for _, raw := range []string{
		`{"jsonrpc":"2.0","method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":null,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":true,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":[],"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":{},"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":1.5,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":1.00000000000000000001,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":9223372036854775808.5,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":15e-1,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":5e-99999999999999999999,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":01,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":1e99999999999999999999,"method":"status","params":{}}`,
		`{"jsonrpc":"1.0","id":1,"method":"status","params":{}}`,
		`{"jsonrpc":"2.0","id":"ok","method":"status","params":{"dev":false}}`,
		`{"jsonrpc":"2.0","id":1,"method":"pair","params":{"dev":null}}`,
		`{"jsonrpc":"2.0","id":1,"method":"devices.revoke","params":{}}`,
	} {
		t.Run("invalid", func(t *testing.T) {
			c, err := net.DialTimeout("unix", "admin.sock", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			}()
			if _, err := io.WriteString(c, raw); err != nil {
				t.Fatal(err)
			}
			select {
			case wire := <-l.completed:
				var reply struct {
					ID    json.RawMessage
					Error struct{ Code int }
				}
				if err := json.Unmarshal(wire.response.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				if string(reply.ID) != "null" || reply.Error.Code != -32600 {
					t.Errorf("%s: id=%s code=%d", raw, reply.ID, reply.Error.Code)
				}
				response(t, &wire.response)
			case <-time.After(6 * time.Second):
				t.Fatal("admin reply timed out")
			}
		})
	}
	for _, id := range []string{`1`, `-3`, `0`, `1.0`, `1e2`, `1.5e1`, `100e-2`, `-2.50E+1`, `0.0e-5`, `9223372036854775808`, `"x"`} {
		t.Run("valid id "+id, func(t *testing.T) {
			c, err := net.DialTimeout("unix", "admin.sock", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			}()
			if _, err := io.WriteString(c, `{"jsonrpc":"2.0","id":`+id+`,"method":"status","params":{}}`); err != nil {
				t.Fatal(err)
			}
			select {
			case wire := <-l.completed:
				var reply struct {
					ID    json.RawMessage
					Error *struct{ Code int }
				}
				if err := json.Unmarshal(wire.response.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				if string(reply.ID) != id || reply.Error != nil {
					t.Errorf("id %s: reply id=%s error=%v", id, reply.ID, reply.Error)
				}
				request(t, &wire.request)
				response(t, &wire.response)
			case <-time.After(6 * time.Second):
				t.Fatal("admin reply timed out")
			}
		})
	}
	for _, q := range []admin.Request{
		{Method: "status"},
		{Method: "pair"},
		{Method: "pair", Params: admin.Params{Dev: true}},
		{Method: "devices.list"},
		{Method: "devices.revoke", Params: admin.Params{ID: "missing"}},
	} {
		t.Run(q.Method, func(t *testing.T) {
			result, err := admin.Call(t.Context(), ".", q)
			if (err != nil) != (q.Method == "devices.revoke") {
				t.Fatalf("unexpected call outcome: %v", err)
			}
			select {
			case wire := <-l.completed:
				request(t, &wire.request)
				response(t, &wire.response)
			case <-time.After(5 * time.Second):
				t.Fatal("socket did not close")
			}
			if q.Method == "devices.list" && (result.Devices == nil || len(result.Devices) != 0) {
				t.Error("expected devices: []")
			}
		})
	}
}
