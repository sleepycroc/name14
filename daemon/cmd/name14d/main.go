// Command name14d serves paired devices on the private network.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/admin"
	"github.com/sleepycroc/name14/daemon/internal/auth"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/pairing"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/server"
	"github.com/sleepycroc/name14/daemon/internal/tailnet"
)

func closeResource(c io.Closer) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Warn("resource.close", "error", err)
	}
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("daemon.failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	home, err := registry.Home()
	if err != nil {
		return err
	}
	flag.StringVar(&home, "home", home, "private daemon directory")
	port := flag.Int("port", 7414, "HTTPS port")
	loop := flag.Bool("dev-loopback-only", false, "listen only on loopback")
	dir := flag.String("adapters-dir", "", "adapter manifests (default: <home>/adapters)")
	dev := os.Getenv("NAME14_DEV") == "1"
	var offset time.Duration
	if dev {
		flag.DurationVar(&offset, "dev-retention-offset", 0, "shift only device retention checks")
	}
	flag.Parse()
	if home == "" || *port < 1 || *port > 65535 || flag.NArg() != 0 {
		return fmt.Errorf("invalid daemon options")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var ip netip.Addr
	var dns string
	var local []netip.Addr
	if !*loop {
		ip, err = tailnet.IPv4(ctx)
		if err != nil {
			return err
		}
		dns = tailnet.DNS(ctx)
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return err
		}
		for _, a := range addrs {
			if p, e := netip.ParsePrefix(a.String()); e == nil {
				local = append(local, p.Addr())
			}
		}
	}
	hosts, err := tailnet.Addresses(ip, local, *loop)
	if err != nil {
		return err
	}
	var listeners []net.Listener
	for _, host := range hosts {
		l, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(*port)))
		if err != nil {
			return err
		}
		defer closeResource(l)
		listeners = append(listeners, l)
	}
	c := clock.Real{}
	db, err := registry.Open(ctx, home, c)
	if err != nil {
		return err
	}
	defer closeResource(db.DB())
	sock, err := admin.Listen(home)
	if err != nil {
		return err
	}
	defer closeResource(sock)
	cert, fp, err := tailnet.Identity(home, hosts, dns)
	if err != nil {
		return err
	}
	name, err := os.Hostname()
	if err != nil {
		return err
	}
	host := pairing.Host{Name: name, Fingerprint: fp, Port: *port, Hosts: hosts[: len(hosts)-1 : len(hosts)-1]}
	manager := auth.New(db, auth.Config{Clock: c, Fingerprint: fp, RetentionOffset: offset})
	s := server.New(pairing.Service{Host: host, Registry: db, Clock: c}, manager, dev)
	adapters, err := (bridge{home: home, dir: *dir, dev: dev}).mount(ctx, s)
	if err != nil {
		return err
	}
	defer adapters.Close()
	h := &http.Server{Handler: s, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}}
	results := make(chan error, len(listeners)+2)
	for _, l := range listeners {
		go func() { results <- h.ServeTLS(l, "", "") }()
	}
	go func() { results <- admin.Serve(ctx, sock, s) }()
	go func() { results <- s.RunSweep(ctx) }()
	slog.Info("daemon.ready", "addresses", hosts, "port", *port)
	remaining := cap(results)
	select {
	case <-ctx.Done():
	case err = <-results:
		remaining--
		if errors.Is(err, context.Canceled) {
			err = nil
		}
	}
	stop()
	closeResource(sock)
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = errors.Join(err, h.Shutdown(shutdown))
	for range remaining {
		if e := <-results; e != nil && !errors.Is(e, http.ErrServerClosed) && !errors.Is(e, context.Canceled) && !errors.Is(e, net.ErrClosed) {
			err = errors.Join(err, e)
		}
	}
	return err
}
