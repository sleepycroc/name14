package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"time"
	"uuid"
)

type options struct {
	space, query, status, thread, text, source, sha, out string
	attach                                               []string
	since                                                int64
	count                                                int
	timeout                                              time.Duration
}

func parse(cmd string, args []string) (options, error) {
	var o options
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var required []string
	switch cmd {
	case "threads-list":
		f.StringVar(&o.space, "space", "", "space ID")
		f.StringVar(&o.query, "query", "", "search text")
		f.StringVar(&o.status, "status", "", "keep only working, waiting or done threads")
		required = []string{"space"}
	case "threads-get":
		f.StringVar(&o.space, "space", "", "space ID")
		f.StringVar(&o.thread, "thread", "", "thread ID")
		required = []string{"space", "thread"}
	case "send":
		f.StringVar(&o.space, "space", "", "space ID")
		f.StringVar(&o.thread, "thread", "", "thread ID; omit to start a new thread")
		f.StringVar(&o.text, "text", "", "message text")
		f.StringVar(&o.source, "source", "text", "text or voice")
		f.Func("attach", "file to upload and attach; repeatable", func(path string) error {
			o.attach = append(o.attach, path)
			return nil
		})
		required = []string{"space"}
	case "blob-get":
		f.StringVar(&o.sha, "sha", "", "SHA-256 of the blob")
		f.StringVar(&o.out, "out", "", "file to write")
		required = []string{"sha", "out"}
	case "events":
		f.Int64Var(&o.since, "since", 0, "last handled sequence number")
		f.IntVar(&o.count, "count", 1, "events to print before exiting")
		f.DurationVar(&o.timeout, "timeout", time.Minute, "time allowed for all of them")
	}
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if f.NArg() != 0 {
		return o, fmt.Errorf("%s: unexpected argument %q", cmd, f.Arg(0))
	}
	for _, name := range required {
		if f.Lookup(name).Value.String() == "" {
			return o, fmt.Errorf("%s: --%s is required", cmd, name)
		}
	}
	if o.status != "" && !slices.Contains([]string{"working", "waiting", "done"}, o.status) {
		return o, fmt.Errorf("%s: --status must be working, waiting or done", cmd)
	}
	if cmd == "events" && o.count < 1 {
		return o, fmt.Errorf("%s: --count must be at least 1", cmd)
	}
	return o, nil
}

func (c client) command(cmd string, args []string, stdout io.Writer) error {
	o, err := parse(cmd, args)
	if err != nil {
		return err
	}
	switch cmd {
	case "threads-list":
		return c.listThreads(o, stdout)
	case "threads-get":
		return c.printCall(stdout, "threads.get", map[string]any{"space": o.space, "thread": o.thread})
	case "send":
		return c.send(o, stdout)
	case "blob-get":
		return c.getBlob(o, stdout)
	case "events":
		return c.events(o, stdout)
	}
	return errors.New(usage)
}

func (c client) chat(method string, params map[string]any) (json.RawMessage, error) {
	var result json.RawMessage
	err := c.call("apps/dori-dock/call", map[string]any{"method": method, "params": params}, &result)
	return result, err
}

func (c client) printCall(stdout io.Writer, method string, params map[string]any) error {
	result, err := c.chat(method, params)
	if err != nil {
		return err
	}
	return printJSON(stdout, result)
}

// printJSON writes value as one line.
func printJSON(stdout io.Writer, value []byte) error {
	var line bytes.Buffer
	if err := json.Compact(&line, value); err != nil {
		return err
	}
	line.WriteByte('\n')
	_, err := stdout.Write(line.Bytes())
	return err
}

// listThreads filters by status here because threads.list has no status parameter.
func (c client) listThreads(o options, stdout io.Writer) error {
	params := map[string]any{"space": o.space}
	if o.query != "" {
		params["query"] = o.query
	}
	result, err := c.chat("threads.list", params)
	if err != nil {
		return err
	}
	if o.status == "" {
		return printJSON(stdout, result)
	}
	var list struct {
		Threads []json.RawMessage `json:"threads"`
	}
	if err = json.Unmarshal(result, &list); err != nil {
		return err
	}
	kept := []json.RawMessage{}
	for _, raw := range list.Threads {
		var thread struct{ Status string }
		if err = json.Unmarshal(raw, &thread); err != nil {
			return err
		}
		if thread.Status == o.status {
			kept = append(kept, raw)
		}
	}
	list.Threads = kept
	filtered, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return printJSON(stdout, filtered)
}

func (c client) send(o options, stdout io.Writer) error {
	attachments := []string{}
	for _, path := range o.attach {
		sha, err := c.putBlob(path)
		if err != nil {
			return err
		}
		attachments = append(attachments, sha)
	}
	params := map[string]any{
		"space": o.space, "text": o.text, "source": o.source,
		"attachments": attachments, "idempotencyKey": uuid.NewV4().String(),
	}
	if o.thread != "" {
		params["thread"] = o.thread
	}
	return c.printCall(stdout, "threads.send", params)
}
