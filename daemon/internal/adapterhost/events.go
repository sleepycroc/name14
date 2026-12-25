package adapterhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/push"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func init() {
	// Include device events in the same retention window. Record a finish in
	// the transaction that publishes it, not before a potentially failed append.
	registry.RegisterMigration("chat-events-v1", `
 DELETE FROM events WHERE seq <= (SELECT seq FROM events ORDER BY seq DESC LIMIT 1 OFFSET 10000);
 CREATE TRIGGER retain_events AFTER INSERT ON events BEGIN
   DELETE FROM events WHERE seq <= NEW.seq-10000;
 END;
 CREATE TABLE chat_baselines(app TEXT,space TEXT,PRIMARY KEY(app,space));
 CREATE TABLE chat_finishes(app TEXT,space TEXT,thread TEXT,finished_at TEXT NOT NULL,
   PRIMARY KEY(app,space,thread));
 CREATE TRIGGER record_finish AFTER INSERT ON events WHEN NEW.type='thread.done' BEGIN
   INSERT OR REPLACE INTO chat_finishes VALUES(NEW.app,NEW.space,
     json_extract(NEW.payload,'$.thread.id'),json_extract(NEW.payload,'$.thread.finishedAt'));
 END;`)
}

type thread struct {
	ID           string
	DisplayTitle string
	FinishedAt   *time.Time
}

type payload struct {
	Thread json.RawMessage `json:"thread"`
}

// Serialize ready snapshots and live events outside the reader. Once a
// finish is committed, an adapter crash must not cancel the outgoing push.
func (a *adapter) consume(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-a.events:
			if err := a.event(ctx, e); err != nil && ctx.Err() == nil {
				slog.Warn("adapter.event", "app", a.ID, "event", e.Event, "error", err)
			}
		}
	}
}

func (a *adapter) event(ctx context.Context, e frame) error {
	if e.Space == "" {
		return errors.New("missing event space")
	}
	switch e.Event {
	case "ready":
		return a.reconcile(ctx, e.Space)
	case "thread.changed", "thread.done":
		var data struct{ Thread thread }
		if json.Unmarshal(e.Payload, &data) != nil || data.Thread.ID == "" {
			return errors.New("invalid thread event")
		}
		if e.Event == "thread.done" {
			return a.finish(ctx, e, data.Thread)
		}
		_, publishErr := a.publish(ctx, e)
		_, getErr := a.get(ctx, getParams{threadRef: threadRef{e.Space, data.Thread.ID}})
		return errors.Join(publishErr, getErr)
	default:
		return nil
	}
}

func (a *adapter) publish(ctx context.Context, e frame) (int64, error) {
	return a.cfg.Registry.Publish(ctx, registry.Event{Type: e.Event, App: &a.ID, Space: &e.Space, Payload: e.Payload})
}

func (a *adapter) reconcile(ctx context.Context, space string) error {
	raw, err := a.call(ctx, "threads.list", listParams{Space: space})
	if err != nil {
		return err
	}
	var list struct{ Threads []json.RawMessage }
	if json.Unmarshal(raw, &list) != nil || list.Threads == nil {
		return errors.New("invalid thread list")
	}
	threads := make([]thread, len(list.Threads))
	for i, item := range list.Threads {
		if json.Unmarshal(item, &threads[i]) != nil || threads[i].ID == "" {
			return errors.New("invalid thread")
		}
	}
	// Even an empty first list establishes a baseline. Newly created threads
	// finished while offline must notify on the next ready.
	first := false
	err = a.cfg.Registry.Transaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO chat_baselines VALUES(?,?)", a.ID, space)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		first = true
		for _, t := range threads {
			if t.FinishedAt == nil {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO chat_finishes VALUES(?,?,?,?)", a.ID, space, t.ID, t.FinishedAt.UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || first {
		return err
	}
	var failures []error
	for i, t := range threads {
		if t.FinishedAt == nil {
			continue
		}
		data, err := json.Marshal(payload{list.Threads[i]})
		if err != nil {
			return err
		}
		if err := a.finish(ctx, frame{Event: "thread.done", Space: space, Payload: data}, t); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// The single ordered event consumer per app serializes live finishes and
// ready snapshots, including across process restarts. Compare instants, not strings.
func (a *adapter) finish(ctx context.Context, e frame, t thread) error {
	if t.FinishedAt == nil {
		return errors.New("missing finish time")
	}
	var last string
	err := a.cfg.Registry.DB().QueryRowContext(ctx, "SELECT finished_at FROM chat_finishes WHERE app=? AND space=? AND thread=?", a.ID, e.Space, t.ID).Scan(&last)
	switch {
	case err == nil:
		prev, err := time.Parse(time.RFC3339Nano, last)
		if err != nil {
			return err
		}
		if !t.FinishedAt.After(prev) {
			return nil
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	seq, err := a.publish(ctx, e)
	if err != nil {
		return err
	}
	title := []rune(t.DisplayTitle)
	return a.cfg.Notify(ctx, push.Notification{Title: "Dori 작업 완료", Body: string(title[:min(120, len(title))]), App: a.ID, Space: e.Space, Thread: t.ID, Seq: seq})
}
