package auth

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func (m *Manager) retentionNow() time.Time { return m.cfg.Clock.Now().Add(m.cfg.RetentionOffset) }

// Invalidate grants but keep a denial receipt until the original expiry.
func (m *Manager) drop(id registry.DeviceID, reason error) {
	for hash, g := range m.tokens {
		if g.id == id {
			m.tokens[hash] = grant{expires: g.expires, denied: reason}
		}
	}
}

func (m *Manager) active(ctx context.Context, id registry.DeviceID, refresh time.Duration) error {
	err := m.store.Active(ctx, id, registry.Access{Now: m.retentionNow(), Refresh: refresh})
	if errors.Is(err, registry.ErrExpired) || errors.Is(err, registry.ErrRevoked) {
		m.drop(id, err)
	}
	return err
}

func (m *Manager) Revoke(ctx context.Context, id registry.DeviceID, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.Revoke(ctx, id, registry.Revocation{At: m.retentionNow(), By: by}); err != nil {
		return err
	}
	m.drop(id, registry.ErrRevoked)
	return nil
}

func (m *Manager) Devices(ctx context.Context, current registry.DeviceID) ([]registry.Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.Devices(ctx, current)
	if err != nil {
		return nil, err
	}
	active := list[:0]
	for _, d := range list {
		err := m.active(ctx, d.ID, -1)
		switch {
		case err == nil:
			active = append(active, d)
		case errors.Is(err, registry.ErrExpired), errors.Is(err, registry.ErrRevoked):
			continue
		default:
			return nil, err
		}
	}
	return active, nil
}

func (m *Manager) Sweep(ctx context.Context) error {
	if _, err := m.Devices(ctx, ""); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.cfg.Clock.Now()
	for k, g := range m.tokens {
		if !now.Before(g.expires) {
			delete(m.tokens, k)
		}
	}
	for k, t := range m.nonces {
		if !now.Before(t.expires) {
			delete(m.nonces, k)
		}
	}
	return m.store.Transaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM session_nonces WHERE expires_at<=?", now.UnixNano()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM pairing_codes WHERE expires_at<=?", now.UnixNano())
		return err
	})
}

// Check-and-send is ordered with revoke. Send must be deadline bounded.
func (m *Manager) WithActive(ctx context.Context, id registry.DeviceID, send func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.active(ctx, id, -1); err != nil {
		return err
	}
	return send()
}

func (m *Manager) Heartbeat(ctx context.Context, id registry.DeviceID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active(ctx, id, time.Minute)
}
