package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type Event struct {
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	App     *string         `json:"app"`
	Space   *string         `json:"space"`
	Payload json.RawMessage `json:"payload"`
}
type EventSink interface {
	Publish(context.Context, Event) (int64, error)
}

func Control(kind string, seq int64) Event {
	return Event{Seq: seq, Type: kind, Payload: json.RawMessage(`{}`)}
}

func (r *Registry) Publish(ctx context.Context, e Event) (int64, error) {
	var seq int64
	err := r.Transaction(ctx, func(tx *sql.Tx) error {
		var err error
		seq, err = insertEvent(tx, e, r.clock.Now())
		return err
	})
	if err == nil {
		r.signal()
	}
	return seq, err
}

func insertEvent(tx *sql.Tx, e Event, now time.Time) (int64, error) {
	res, err := tx.Exec("INSERT INTO events(created_at,type,app,space,payload) VALUES(?,?,?,?,?)", now.UnixNano(), e.Type, e.App, e.Space, string(e.Payload))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Subscribe before reading to avoid losing a commit between replay and wait.
func (r *Registry) Changes() <-chan struct{} { r.mu.Lock(); defer r.mu.Unlock(); return r.changed }

func (r *Registry) signal() {
	r.mu.Lock()
	defer r.mu.Unlock()
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *Registry) Bounds(ctx context.Context) (int64, int64, error) {
	var first, last int64
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(min(seq),0),coalesce(max(seq),0) FROM events`).Scan(&first, &last)
	return first, last, err
}

func (r *Registry) Since(ctx context.Context, seq int64) ([]Event, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT seq,type,app,space,cast(payload AS BLOB) FROM events WHERE seq>? ORDER BY seq LIMIT 64", seq)
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.Type, &e.App, &e.Space, &e.Payload); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
