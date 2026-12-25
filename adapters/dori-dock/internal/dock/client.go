// Package dock runs dori-dock's versioned JSON API commands.
package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

const (
	bundledBinary = "/Applications/dori-dock.app/Contents/Resources/bin/dori-dock"

	apiVersion  = 1
	callTimeout = 30 * time.Second
	sendTimeout = 60 * time.Second
	// exitGrace bounds the wait for output pipes that a killed dori-dock's own children may still hold.
	exitGrace = 2 * time.Second
)

// FindBinary returns DORI_DOCK_BIN, else the installed app's command, else dori-dock on PATH.
func FindBinary() (string, error) {
	if path := os.Getenv("DORI_DOCK_BIN"); path != "" {
		return path, nil
	}
	if _, err := os.Stat(bundledBinary); err == nil {
		return bundledBinary, nil
	}
	path, err := exec.LookPath("dori-dock")
	if err != nil {
		return "", fmt.Errorf("find dori-dock (set DORI_DOCK_BIN): %w", err)
	}
	return path, nil
}

type ErrorCode string

const (
	CodeUsage    ErrorCode = "usage"
	CodeNotFound ErrorCode = "not_found"
	CodeDelivery ErrorCode = "delivery"
	CodeInternal ErrorCode = "internal"
)

// Error is a failure dori-dock reported.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
}

func (e *Error) Error() string { return "dori-dock " + string(e.Code) + ": " + e.Message }

// Client runs one dori-dock binary. Commands inherit the environment, including DORI_DOCK_HOME.
type Client struct {
	binary string
}

func NewClient(binary string) *Client { return &Client{binary: binary} }

func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	var out struct {
		Profiles []Profile `json:"profiles"`
	}
	err := c.call(ctx, callTimeout, &out, "profiles")
	return out.Profiles, err
}

func (c *Client) Threads(ctx context.Context, dori, query, status string) ([]Thread, error) {
	args := []string{"threads", "--dori", dori}
	if query != "" {
		args = append(args, "--query", query)
	}
	if status != "" {
		args = append(args, "--status", status)
	}
	var out struct {
		Threads []Thread `json:"threads"`
	}
	err := c.call(ctx, callTimeout, &out, args...)
	return out.Threads, err
}

// Messages returns one page of the thread, oldest message first.
func (c *Client) Messages(ctx context.Context, dori, thread string, page Page) (History, error) {
	args := []string{"messages", "--dori", dori, "--thread", thread}
	if page.Limit != nil {
		args = append(args, "--limit", strconv.Itoa(*page.Limit))
	}
	if page.Before != "" {
		args = append(args, "--before", page.Before)
	}
	var out History
	err := c.call(ctx, callTimeout, &out, args...)
	return out, err
}

func (c *Client) Send(ctx context.Context, dori string, message Outgoing) (Sent, error) {
	args := []string{"send", "--dori", dori, "--source", message.Source, "--message-id", message.MessageID}
	if message.Thread != nil {
		args = append(args, "--thread", *message.Thread)
	}
	if message.Text != "" {
		args = append(args, "--text", message.Text)
	}
	for _, path := range message.Files {
		args = append(args, "--attach", path)
	}
	var out Sent
	err := c.call(ctx, sendTimeout, &out, args...)
	return out, err
}

func (c *Client) MarkSeen(ctx context.Context, dori, thread string) error {
	var out struct{}
	return c.call(ctx, callTimeout, &out, "mark-seen", "--dori", dori, "--thread", thread)
}

func (c *Client) command(ctx context.Context, args ...string) (*exec.Cmd, *bytes.Buffer) {
	cmd := exec.CommandContext(ctx, c.binary, append([]string{"api"}, args...)...)
	cmd.WaitDelay = exitGrace
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	return cmd, stderr
}

func (c *Client) call(ctx context.Context, timeout time.Duration, out any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, stderr := c.command(ctx, args...)
	stdout, err := cmd.Output()
	if ctx.Err() != nil {
		return fmt.Errorf("dori-dock api %s: %w", args[0], ctx.Err())
	}
	if err == nil {
		err = decode(stdout, out)
	}
	if err != nil {
		return fmt.Errorf("dori-dock api %s: %w", args[0], explain(err, stderr.Bytes()))
	}
	return nil
}

// explain prefers the error dori-dock wrote to stderr over the exit status that came with it.
func explain(err error, stderr []byte) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	for line := range bytes.Lines(stderr) {
		var report struct {
			Error *Error `json:"error"`
		}
		if json.Unmarshal(line, &report) == nil && report.Error != nil {
			return report.Error
		}
	}
	return fmt.Errorf("%w: %s", err, bytes.TrimSpace(stderr))
}

func decode(line []byte, out any) error {
	var envelope struct {
		API int `json:"api"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil {
		return fmt.Errorf("decode output: %w", err)
	}
	if envelope.API != apiVersion {
		return fmt.Errorf("unsupported API version %d", envelope.API)
	}
	if err := json.Unmarshal(line, out); err != nil {
		return fmt.Errorf("decode output: %w", err)
	}
	return nil
}
