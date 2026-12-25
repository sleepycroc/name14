package registry

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"time"
)

type (
	DeviceID  string
	Retention struct {
		Kind string `json:"kind"`
		Days int    `json:"days,omitzero"`
	}
)

type Device struct {
	ID        DeviceID  `json:"id"`
	Name      string    `json:"name"`
	Platform  string    `json:"platform"`
	Created   time.Time `json:"createdAt"`
	Seen      time.Time `json:"lastSeenAt"`
	Retention Retention `json:"retention"`
	Current   bool      `json:"current"`
}

var (
	ErrExpired = errors.New("expired")
	ErrRevoked = errors.New("revoked")
)

func (r *Registry) Key(ctx context.Context, id DeviceID) (ed25519.PublicKey, error) {
	var key []byte
	err := r.db.QueryRowContext(ctx, "SELECT public_key FROM devices WHERE id=?", id).Scan(&key)
	return key, err
}

func (r *Registry) Devices(ctx context.Context, current DeviceID) ([]Device, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,name,platform,created_at,last_seen_at,retention_kind,retention_seconds/86400 FROM devices WHERE revoked_at IS NULL ORDER BY created_at,id`)
	if err != nil {
		return nil, err
	}
	defer closeRows(rows)
	out := []Device{}
	for rows.Next() {
		var d Device
		var created, seen int64
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &created, &seen, &d.Retention.Kind, &d.Retention.Days); err != nil {
			return nil, err
		}
		d.Created = time.Unix(0, created).UTC()
		d.Seen = time.Unix(0, seen).UTC()
		d.Current = d.ID == current
		out = append(out, d)
	}
	return out, rows.Err()
}

// Access is serialized with revocations by the session manager. Negative
// Refresh means check only; zero is a fresh session.
type Access struct {
	Now     time.Time
	Refresh time.Duration
}

func (r *Registry) Active(ctx context.Context, id DeviceID, a Access) error {
	var seen, seconds int64
	var reason sql.NullString
	if err := r.db.QueryRowContext(ctx, "SELECT last_seen_at,retention_seconds,revoked_by FROM devices WHERE id=?", id).Scan(&seen, &seconds, &reason); err != nil {
		return err
	}
	if reason.String == "expiry" {
		return ErrExpired
	}
	if reason.Valid {
		return ErrRevoked
	}
	elapsed := a.Now.Sub(time.Unix(0, seen))
	if seconds > 0 && elapsed > time.Duration(seconds)*time.Second {
		if err := r.Revoke(ctx, id, Revocation{a.Now, "expiry"}); err != nil {
			return err
		}
		return ErrExpired
	}
	if a.Refresh >= 0 && elapsed >= a.Refresh {
		_, err := r.db.ExecContext(ctx, "UPDATE devices SET last_seen_at=? WHERE id=? AND revoked_at IS NULL", a.Now.UnixNano(), id)
		return err
	}
	return nil
}

type Revocation struct {
	At time.Time
	By string
}

func (r *Registry) Revoke(ctx context.Context, id DeviceID, v Revocation) error {
	return r.deviceChange(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE devices SET revoked_at=?,revoked_by=?,push_key=NULL WHERE id=? AND revoked_at IS NULL", v.At.UnixNano(), v.By, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM push_tokens WHERE device_id=?", id)
		return err
	})
}

func (r *Registry) deviceChange(ctx context.Context, change func(*sql.Tx) error) error {
	err := r.Transaction(ctx, func(tx *sql.Tx) error {
		if err := change(tx); err != nil {
			return err
		}
		_, err := insertEvent(tx, Control("devices.changed", 0), r.clock.Now())
		return err
	})
	if err == nil {
		r.signal()
	}
	return err
}

type PushToken struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
}

func (r *Registry) SavePush(ctx context.Context, id DeviceID, p PushToken) error {
	res, err := r.db.ExecContext(ctx, `INSERT OR REPLACE INTO push_tokens(device_id,provider,token,updated_at) SELECT id,?,?,? FROM devices WHERE id=? AND revoked_at IS NULL`, p.Provider, p.Token, r.clock.Now().UnixNano(), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrRevoked
	}
	return err
}
