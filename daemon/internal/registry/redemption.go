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
}

var errRetry = errors.New("already paired with this key")

// Include used codes only for idempotent retries by the same active key.
// Scan every candidate before acting; SQLite never receives the submitted digest.
func (e Enrollment) match(ctx context.Context, tx *sql.Tx, now int64) (int64, DeviceID, error) {
	rows, err := tx.QueryContext(ctx, `SELECT c.rowid,c.code_hash,c.device_id
 FROM pairing_codes c LEFT JOIN devices d ON d.id=c.device_id
 WHERE c.expires_at>? AND (c.used_at IS NULL OR (d.public_key=? AND d.revoked_at IS NULL))`, now, e.Key)
	if err != nil {
		return 0, "", err
	}
	defer closeRows(rows)
	var matched int64
	var previous DeviceID
	for rows.Next() {
		var row int64
		var digest []byte
		var device sql.NullString
		if err := rows.Scan(&row, &digest, &device); err != nil {
			return 0, "", err
		}
		if subtle.ConstantTimeCompare(digest, e.Hash[:]) == 1 {
			matched = row
			previous = DeviceID(device.String)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	if matched == 0 {
		return 0, "", sql.ErrNoRows
	}
	return matched, previous, nil
}

func (r *Registry) Redeem(ctx context.Context, e Enrollment) (DeviceID, error) {
	var id DeviceID
	err := r.deviceChange(ctx, func(tx *sql.Tx) error {
		now := r.clock.Now().UnixNano()
		row, previous, err := e.match(ctx, tx, now)
		if err != nil {
			return err
		}
		if previous != "" {
			id = previous
			return errRetry
		}
		var raw [16]byte
		rand.Read(raw[:])
		id = DeviceID("dev_" + hex.EncodeToString(raw[:]))
		res, err := tx.ExecContext(ctx, `UPDATE pairing_codes SET used_at=?,device_id=? WHERE rowid=? AND expires_at>? AND used_at IS NULL`, now, id, row, now)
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
		_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,name,platform,public_key,created_at,last_seen_at,retention_kind,retention_seconds) VALUES(?,?,?,?,?,?,?,?)`, id, e.Name, e.Platform, e.Key, now, now, e.Retention.Kind, e.Retention.Days*int((24*time.Hour)/time.Second))
		return err
	})
	if errors.Is(err, errRetry) {
		return id, nil
	}
	return id, err
}
