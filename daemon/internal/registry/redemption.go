package registry

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

type Enrollment struct {
	Key            []byte
	Name, Platform string
	Retention      Retention
	Hash           [32]byte
	PushKey        []byte
}

// Registration identifies a paired device. Pairing is a random value that every
// push to the device carries, so its phone can drop pushes from other pairings.
type Registration struct {
	ID      DeviceID
	Pairing string
}

var errRetry = errors.New("already paired with this key")

// Include used codes only for idempotent retries by the same active key.
// Scan every candidate before acting; SQLite never receives the submitted digest.
func (e Enrollment) match(ctx context.Context, tx *sql.Tx, now int64) (int64, Registration, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.rowid,c.code_hash,c.device_id,d.pairing
 FROM pairing_codes c LEFT JOIN devices d ON d.id=c.device_id
 WHERE c.expires_at>? AND (c.used_at IS NULL OR (d.public_key=? AND d.revoked_at IS NULL))`, now, e.Key)
	if err != nil {
		return 0, Registration{}, err
	}
	defer closeRows(rows)
	var matched int64
	var previous Registration
	for rows.Next() {
		var row int64
		var digest []byte
		var device, pairing sql.NullString
		if err := rows.Scan(&row, &digest, &device, &pairing); err != nil {
			return 0, Registration{}, err
		}
		if subtle.ConstantTimeCompare(digest, e.Hash[:]) == 1 {
			matched = row
			previous = Registration{DeviceID(device.String), pairing.String}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, Registration{}, err
	}
	if matched == 0 {
		return 0, Registration{}, sql.ErrNoRows
	}
	return matched, previous, nil
}

func (r *Registry) Redeem(ctx context.Context, e Enrollment) (Registration, error) {
	var device Registration
	err := r.deviceChange(ctx, func(tx *sql.Tx) error {
		now := r.clock.Now().UnixNano()
		row, previous, err := e.match(ctx, tx, now)
		if err != nil {
			return err
		}
		if previous.ID != "" {
			device = previous
			return errRetry
		}
		device = Registration{ID: DeviceID("dev_" + randomHex()), Pairing: randomHex()}
		res, err := tx.ExecContext(ctx, `UPDATE pairing_codes SET used_at=?,device_id=? WHERE rowid=? AND expires_at>? AND used_at IS NULL`, now, device.ID, row, now)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return sql.ErrNoRows
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,name,platform,public_key,created_at,last_seen_at,retention_kind,retention_seconds,pairing,push_key) VALUES(?,?,?,?,?,?,?,?,?,?)`, device.ID, e.Name, e.Platform, e.Key, now, now, e.Retention.Kind, e.Retention.Days*int((24*time.Hour)/time.Second), device.Pairing, e.PushKey)
		return err
	})
	if errors.Is(err, errRetry) {
		// The phone never saw the first response and may have made a new key since.
		_, err = r.db.ExecContext(ctx, "UPDATE devices SET push_key=? WHERE id=? AND revoked_at IS NULL", e.PushKey, device.ID)
	}
	return device, err
}

// randomHex returns 128 random bits.
func randomHex() string {
	var raw [16]byte
	rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}
