package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
)

type Params struct {
	Dev bool   `json:"dev,omitempty"`
	ID  string `json:"id,omitempty"`
}
type Request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  Params          `json:"params"`
}
type Result struct {
	Link    string            `json:"link,omitempty"`
	Devices []registry.Device `json:"devices,omitzero"`
	Status  string            `json:"status,omitempty"`
}
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
type response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  *Result         `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func closeResource(c io.Closer) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Warn("resource.close", "error", err)
	}
}

func socket(home string) string { return filepath.Join(home, "admin.sock") }
func Listen(home string) (net.Listener, error) {
	path := socket(home)
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			closeResource(c)
			return nil, errors.New("daemon already running")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err = os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0o600); err != nil {
		return nil, errors.Join(err, l.Close())
	}
	return l, nil
}

func Serve(ctx context.Context, l net.Listener, s *server.Server) error {
	var group sync.WaitGroup
	defer group.Wait()
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		group.Go(func() {
			defer closeResource(c)
			if c.SetDeadline(time.Now().Add(5*time.Second)) != nil {
				return
			}
			var q Request
			resp := response{Version: "2.0"}
			if json.NewDecoder(io.LimitReader(c, 4096)).Decode(&q) != nil || q.Version != "2.0" {
				resp.Error = &rpcError{-32600, "invalid request"}
			} else {
				resp.ID = q.ID
				result, err := execute(ctx, s, q)
				if err != nil {
					resp.Error = &rpcError{-32000, err.Error()}
				} else {
					resp.Result = &result
				}
			}
			if err := json.NewEncoder(c).Encode(resp); err != nil {
				return
			}
		})
	}
}

func execute(ctx context.Context, s *server.Server, q Request) (Result, error) {
	switch q.Method {
	case "status":
		return Result{Status: "running: " + s.Host.Name}, nil
	case "pair":
		link, err := s.Link(ctx, q.Params.Dev)
		return Result{Link: link}, err
	case "devices.list":
		d, err := s.Auth.Devices(ctx, "")
		return Result{Devices: d}, err
	case "devices.revoke":
		ds, err := s.Auth.Devices(ctx, "")
		if err != nil {
			return Result{}, err
		}
		var target registry.DeviceID
		for _, d := range ds {
			if strings.HasPrefix(string(d.ID), q.Params.ID) {
				if target != "" {
					return Result{}, errors.New("ambiguous device prefix")
				}
				target = d.ID
			}
		}
		if target == "" || q.Params.ID == "" {
			return Result{}, errors.New("unknown device")
		}
		return Result{Status: "revoked " + string(target)}, s.Auth.Revoke(ctx, target, "mac")
	default:
		return Result{}, errors.New("unknown method")
	}
}

func Call(ctx context.Context, home string, q Request) (Result, error) {
	c, err := new(net.Dialer).DialContext(ctx, "unix", socket(home))
	if err != nil {
		return Result{}, err
	}
	defer closeResource(c)
	if err = c.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		return Result{}, err
	}
	q.Version = "2.0"
	q.ID = json.RawMessage("1")
	if err = json.NewEncoder(c).Encode(q); err != nil {
		return Result{}, err
	}
	var resp response
	if err = json.NewDecoder(c).Decode(&resp); err != nil {
		return Result{}, err
	}
	if resp.Error != nil {
		return Result{}, errors.New(resp.Error.Message)
	}
	if resp.Result == nil {
		return Result{}, errors.New("missing admin result")
	}
	return *resp.Result, nil
}
