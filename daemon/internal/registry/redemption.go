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

func (r *Registry) Redeem(ctx context.Context, e Enrollment) (DeviceID, error) {
	var id DeviceID
	err := r.deviceChange(ctx, func(tx *sql.Tx) error {
		now := r.clock.Now().UnixNano()
		var stored []byte
		var previous sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT code_hash,device_id FROM pairing_codes WHERE code_hash=? AND expires_at>?`, e.Hash[:], now).Scan(&stored, &previous); err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(stored, e.Hash[:]) != 1 {
			return sql.ErrNoRows
		}
		if previous.Valid {
			if err := tx.QueryRowContext(ctx, `SELECT id FROM devices WHERE id=? AND public_key=? AND revoked_at IS NULL`, previous.String, e.Key).Scan(&id); err != nil {
				return err
			}
			return errRetry
		}
		var raw [16]byte
		rand.Read(raw[:])
		id = DeviceID("dev_" + hex.EncodeToString(raw[:]))
		res, err := tx.ExecContext(ctx, `UPDATE pairing_codes SET used_at=?,device_id=? WHERE code_hash=? AND expires_at>? AND used_at IS NULL`, now, id, e.Hash[:], now)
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
