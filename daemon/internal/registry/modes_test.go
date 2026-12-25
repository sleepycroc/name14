package registry_test

import (
	"os"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/admin"
	"github.com/sleepycroc/name14/daemon/internal/clock"
	"github.com/sleepycroc/name14/daemon/internal/registry"
	"github.com/sleepycroc/name14/daemon/internal/tailnet"
)

func TestPrivateDaemonFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := t.Context()
	r, err := registry.Open(ctx, ".", clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := r.DB().Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err := r.DB().ExecContext(ctx, `PRAGMA journal_mode=WAL; CREATE TABLE mode_test(n INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tailnet.Identity(".", []string{"127.0.0.1"}, ""); err != nil {
		t.Fatal(err)
	}
	sock, err := admin.Listen(".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sock.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, path := range []string{"registry.db", "registry.db-wal", "registry.db-shm", "tls/identity.pem", "admin.sock"} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: got %04o, want 0600", path, info.Mode().Perm())
		}
	}
}
