// Command name14-fakepush is a development-only stand-in for APNs and FCM that records every push it receives.
//
// Point push.json at the printed URL: apns.baseURL and fcm.baseURL to the URL itself, fcm.tokenURL to <URL>/token.
// The certificate is self-signed and new on every start; clients trust it through the --cert-out file.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const shutdownTimeout = 5 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "name14-fakepush:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("name14-fakepush", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:7415", "address to listen on; port 0 picks a free one")
	recordPath := flags.String("record", "", "JSONL file that each request is appended to (required)")
	certOut := flags.String("cert-out", "", "file to write the self-signed certificate to, as PEM")
	apnsStatus := flags.Int("apns-status", http.StatusOK, "status to answer every APNs push with")
	fcmStatus := flags.Int("fcm-status", http.StatusOK, "status to answer every FCM send with")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *recordPath == "" {
		return errors.New("--record is required")
	}
	for _, status := range []int{*apnsStatus, *fcmStatus} {
		if status < 200 || status > 599 {
			return fmt.Errorf("forced status %d is not between 200 and 599", status)
		}
	}

	record, err := os.OpenFile(*recordPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open record file: %w", err)
	}
	defer record.Close()
	cert, certPEM, err := selfSignedCert()
	if err != nil {
		return err
	}
	if *certOut != "" {
		if err := os.WriteFile(*certOut, certPEM, 0o644); err != nil {
			return fmt.Errorf("write certificate: %w", err)
		}
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, err := fmt.Fprintf(stdout, "listening on https://%s\n", listener.Addr()); err != nil {
		return fmt.Errorf("print address: %w", err)
	}
	server := &http.Server{
		Handler:           newHandler(record, *apnsStatus, *fcmStatus),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
	}
	served := make(chan error, 1)
	go func() { served <- server.ServeTLS(listener, "", "") }()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}
