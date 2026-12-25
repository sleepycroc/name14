package dock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
)

// Watch runs `api watch` and passes each event to handle, in order.
// It returns only when the command stops, so its error is never nil.
func (c *Client) Watch(ctx context.Context, dori string, handle func(Event)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, stderr := c.command(ctx, "watch", "--dori", dori)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("watch %s: %w", dori, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("watch %s: %w", dori, err)
	}
	// A leftover child of the killed command could keep the pipe open, so unblock the read here.
	stop := context.AfterFunc(ctx, func() { stdout.Close() })
	defer stop()

	readErr := readEvents(stdout, handle)
	cancel()
	waitErr := cmd.Wait()
	if !errors.Is(readErr, io.EOF) {
		return fmt.Errorf("watch %s: %w", dori, readErr)
	}
	if waitErr != nil {
		return fmt.Errorf("watch %s: %w", dori, explain(waitErr, stderr.Bytes()))
	}
	return fmt.Errorf("watch %s: command exited", dori)
}

func readEvents(stdout io.Reader, handle func(Event)) error {
	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return err
		}
		var event Event
		if err := decode(line, &event); err != nil {
			return err
		}
		handle(event)
	}
}
