// Package adapterhost supervises local chat@1 adapters and bridges their stdio to paired phones.
package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
	"github.com/sleepycroc/name14/daemon/internal/push"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

type App struct {
	ID       string `json:"id"`
	Contract string `json:"contract"`
}

type Manifest struct {
	App
	Command []string          `json:"command"`
	Env     map[string]string `json:"env"`
}

type Config struct {
	Home, Dir string
	Store     *blobs.Store
	Registry  *registry.Registry
	Notify    func(context.Context, push.Notification) error
}

type Host struct {
	apps    map[string]*adapter
	list    []App
	stop    context.CancelFunc
	running sync.WaitGroup
}

type adapter struct {
	Manifest
	cfg     Config
	current atomic.Pointer[connection]
	events  chan frame
}

var appID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func Start(ctx context.Context, cfg Config) (*Host, error) {
	home, err := filepath.Abs(cfg.Home)
	if err != nil {
		return nil, err
	}
	cfg.Home = home
	if cfg.Dir == "" {
		cfg.Dir = filepath.Join(home, "adapters")
	}
	entries, err := os.ReadDir(cfg.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	h := &Host{apps: make(map[string]*adapter), list: []App{}}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(cfg.Dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if !appID.MatchString(m.ID) || m.Contract != "chat@1" || len(m.Command) == 0 || m.Command[0] == "" || h.apps[m.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate adapter in %s", path)
		}
		h.apps[m.ID] = &adapter{Manifest: m, cfg: cfg, events: make(chan frame, 256)}
		h.list = append(h.list, m.App)
	}
	ctx, h.stop = context.WithCancel(ctx)
	for _, a := range h.apps {
		started := make(chan struct{})
		h.running.Go(func() { a.consume(ctx) })
		h.running.Go(func() { a.supervise(ctx, started) })
		<-started
	}
	return h, nil
}

func (h *Host) Close() {
	h.stop()
	h.running.Wait()
}

func (a *adapter) supervise(ctx context.Context, started chan struct{}) {
	delay := time.Second
	for {
		begin := time.Now()
		err := a.run(ctx, started)
		started = nil
		if ctx.Err() != nil {
			return
		}
		if time.Since(begin) > 30*time.Second {
			delay = time.Second
		}
		slog.Warn("adapter.restart", "app", a.ID, "delay", delay, "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

func (a *adapter) run(parent context.Context, started chan struct{}) error {
	defer func() {
		if started != nil {
			close(started)
		}
	}()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.Command[0], a.Command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	for k, v := range a.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	stopRead := context.AfterFunc(ctx, func() { out.Close() })
	defer stopRead()
	c := &connection{ctx: ctx, out: make(chan frame), pending: make(map[string]pendingCall), manifest: a.Manifest}
	a.current.Store(c)
	if started != nil {
		close(started)
		started = nil
	}
	var workers sync.WaitGroup
	workers.Go(func() {
		if err := c.write(in); err != nil && ctx.Err() == nil {
			slog.Warn("adapter.write", "app", a.ID, "error", err)
			cancel()
		}
	})
	readErr := a.read(c, out, &workers)
	a.current.Store(nil)
	cancel()
	waitErr := cmd.Wait()
	// An adapter killed without warning cannot stop its own watch processes.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		slog.Warn("adapter.cleanup", "app", a.ID, "error", err)
	}
	workers.Wait()
	return errors.Join(readErr, waitErr)
}

func (a *adapter) read(c *connection, out io.Reader, workers *sync.WaitGroup) error {
	decoder := json.NewDecoder(out)
	for {
		var f frame
		if err := decoder.Decode(&f); err != nil {
			return err
		}
		switch {
		case f.Method != "":
			workers.Go(func() { c.importFile(a.cfg.Store, f, workers) })
		case f.Event != "":
			select {
			case a.events <- f:
			default:
				return errors.New("adapter event queue full")
			}
		default:
			c.resolve(f)
		}
	}
}
