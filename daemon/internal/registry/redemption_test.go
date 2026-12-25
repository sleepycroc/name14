package registry_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func TestRedeemComparesDigestBytesAndConsumesOnlyMatchingRow(t *testing.T) {
	ctx := t.Context()
	c := clock.Real{}
	r, err := registry.Open(ctx, t.TempDir(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := r.DB().Close(); err != nil {
			t.Error(err)
		}
	}()
	// SQLite distinguishes TEXT from BLOB in equality predicates, even for
	// identical bytes. The digest comparison must be made in Go, not SQL.
	target := strings.Repeat("b", 32)
	for _, digest := range []string{strings.Repeat("a", 32), target, strings.Repeat("c", 32)} {
		if _, err := r.DB().ExecContext(ctx, `INSERT INTO pairing_codes(code_hash,expires_at) VALUES(?,?)`, digest, c.Now().Add(time.Minute).UnixNano()); err != nil {
			t.Fatal(err)
		}
	}
	e := registry.Enrollment{Key: make([]byte, 32), Name: "phone", Platform: "ios", Retention: registry.Retention{Kind: "forever"}, Hash: [32]byte([]byte(target))}
	device, err := r.Redeem(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	var used string
	var remaining int
	if err := r.DB().QueryRowContext(ctx, `SELECT code_hash,(SELECT count(*) FROM pairing_codes WHERE used_at IS NULL) FROM pairing_codes WHERE device_id=? AND used_at IS NOT NULL`, device.ID).Scan(&used, &remaining); err != nil {
		t.Fatal(err)
	}
	if used != target || remaining != 2 {
		t.Fatalf("wrong row consumed: remaining=%d", remaining)
	}
}

func TestUpgradeGivesEachPairedDeviceItsOwnPairing(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	old, err := registry.Open(ctx, home, clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.DB().ExecContext(ctx, `ALTER TABLE devices DROP COLUMN pairing;
DELETE FROM schema_version WHERE name='device-pairing-v1';
INSERT INTO devices(id,name,platform,public_key,created_at,last_seen_at,retention_kind,retention_seconds)
VALUES('a','a','ios',x'01',0,0,'forever',0),('b','b','ios',x'02',0,0,'forever',0)`)
	if err := errors.Join(err, old.DB().Close()); err != nil {
		t.Fatal(err)
	}

	upgraded, err := registry.Open(ctx, home, clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.DB().Close()
	var distinct int
	if err := upgraded.DB().QueryRowContext(ctx, `SELECT count(DISTINCT pairing) FROM devices WHERE length(pairing)=32`).Scan(&distinct); err != nil {
		t.Fatal(err)
	}
	if distinct != 2 {
		t.Fatalf("%d distinct pairings for 2 devices", distinct)
	}
}
