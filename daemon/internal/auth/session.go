package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

const maxSkew = 120 * time.Second

var ErrUnauthorized = errors.New("unauthorized")

type Request struct {
	ID        registry.DeviceID `json:"deviceId"`
	Timestamp string            `json:"timestamp"`
	Nonce     string            `json:"nonce"`
	Signature string            `json:"signature"`
}

func (p Request) Message(fp string) []byte {
	return []byte(strings.Join([]string{"name14-session-v1", string(p.ID), p.Timestamp, p.Nonce, fp}, "\n"))
}

type Session struct {
	Token   string    `json:"token"`
	Expires time.Time `json:"expiresAt"`
}
type grant struct {
	id      registry.DeviceID
	expires time.Time
	denied  error
}
type Config struct {
	Clock           clock.Clock
	Fingerprint     string
	RetentionOffset time.Duration
}
type nonceEntry struct {
	expires time.Time
	used    uint64
}

type Manager struct {
	mu       sync.Mutex
	store    *registry.Registry
	cfg      Config
	start    time.Time
	tokens   map[[32]byte]grant
	sequence uint64
	nonces   map[[32]byte]nonceEntry
}

func New(r *registry.Registry, c Config) *Manager {
	return &Manager{store: r, cfg: c, start: c.Clock.Now(), tokens: make(map[[32]byte]grant), nonces: make(map[[32]byte]nonceEntry)}
}

func (m *Manager) Issue(ctx context.Context, p Request) (Session, error) {
	ts, err := time.Parse(time.RFC3339Nano, p.Timestamp)
	now := m.cfg.Clock.Now()
	if err != nil || ts.Before(m.start.Add(-maxSkew)) || now.Sub(ts).Abs() > maxSkew {
		return Session{}, ErrUnauthorized
	}
	nonce, err := base64.StdEncoding.Strict().DecodeString(p.Nonce)
	if err != nil || len(nonce) != 16 || len(p.Nonce) != 24 {
		return Session{}, ErrUnauthorized
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(p.Signature)
	if err != nil || len(sig) != 64 || len(p.Signature) != 88 {
		return Session{}, ErrUnauthorized
	}
	key, err := m.store.Key(ctx, p.ID)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, p.Message(m.cfg.Fingerprint), sig) {
		return Session{}, ErrUnauthorized
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	digest := sha256.Sum256(append(key, nonce...))
	m.sequence++
	if entry, ok := m.nonces[digest]; ok && now.Before(entry.expires) {
		entry.used = m.sequence
		m.nonces[digest] = entry
		return Session{}, ErrUnauthorized
	}
	// Preserve replay protection through a restart, including future-skewed signatures.
	expires := now.Add(10 * time.Minute)
	res, err := m.store.DB().ExecContext(ctx, `INSERT INTO session_nonces VALUES(?,?) ON CONFLICT(digest) DO UPDATE SET expires_at=excluded.expires_at WHERE expires_at<=?`, digest[:], expires.UnixNano(), now.UnixNano())
	if err != nil {
		return Session{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Session{}, err
	}
	if n != 1 {
		return Session{}, ErrUnauthorized
	}
	// Eviction cannot shorten the replay window: SQLite remains authoritative.
	if len(m.nonces) >= 1024 {
		var oldest [32]byte
		age := m.sequence
		for key, entry := range m.nonces {
			if entry.used < age {
				age = entry.used
				oldest = key
			}
		}
		delete(m.nonces, oldest)
	}
	m.nonces[digest] = nonceEntry{expires, m.sequence}
	if err := m.active(ctx, p.ID, 0); err != nil {
		return Session{}, err
	}
	var raw [32]byte
	rand.Read(raw[:])
	s := Session{base64.RawURLEncoding.EncodeToString(raw[:]), now.Add(15 * time.Minute)}
	m.tokens[sha256.Sum256([]byte(s.Token))] = grant{id: p.ID, expires: s.Expires}
	return s, nil
}

func (m *Manager) Authenticate(ctx context.Context, token string) (registry.DeviceID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.tokens[sha256.Sum256([]byte(token))]
	if !ok || !m.cfg.Clock.Now().Before(g.expires) {
		return "", ErrUnauthorized
	}
	if g.denied != nil {
		return "", g.denied
	}
	if err := m.active(ctx, g.id, time.Minute); err != nil {
		return "", err
	}
	return g.id, nil
}
