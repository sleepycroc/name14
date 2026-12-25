package adapterhost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

func TestUnreportedPathNeverEntersBlobStore(t *testing.T) {
	f := setup(t)
	check(t, os.WriteFile(filepath.Join(f.cfg.Home, "private.txt"), []byte("never shared"), 0600))
	raw := f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"denied"}}`, 200)
	var got struct{ Rejected bool }
	check(t, json.Unmarshal([]byte(raw), &got))
	var count int
	check(t, f.cfg.Registry.DB().QueryRow("SELECT count(*) FROM blobs").Scan(&count))
	if !got.Rejected || count != 0 {
		t.Fatalf("rejected=%v blobs=%d", got.Rejected, count)
	}
}

func TestImportGrantsAreLocalToOneHistory(t *testing.T) {
	f := setup(t)
	home := f.cfg.Home
	proof := filepath.Join(home, "proof")
	owner := filepath.Join(home, "owner")
	check(t, os.WriteFile(proof, []byte("shared"), 0600))
	check(t, os.WriteFile(owner, []byte("not shared"), 0600))
	dir := filepath.Join(home, "t", "attachments")
	check(t, os.MkdirAll(dir, 0700))
	link := filepath.Join(dir, "redirect")
	check(t, os.Symlink(owner, link))
	unindexed := filepath.Join(dir, "unindexed.txt")
	unreported := filepath.Join(dir, "unreported.txt")
	check(t, os.WriteFile(unindexed, []byte("not indexed"), 0600))
	check(t, os.WriteFile(unreported, []byte("not in thread"), 0600))
	check(t, os.WriteFile(filepath.Join(dir, ".index.jsonl"), []byte(`{"path":"`+unreported+`"}`+"\n"+`{"path":"`+link+`"}`+"\n"), 0600))
	bin := filepath.Join(home, "test-cli")
	check(t, os.WriteFile(bin, []byte(`#!/bin/sh
test "$1 $2 $3 $4 $5" = "api messages --dori t --thread" || exit 1
case "$6" in
 T) printf '{"api":1,"thread":{"id":"T"},"messages":[{"role":"owner","segments":[{"type":"file","path":"%s","exists":true},{"type":"file","path":"%s","exists":true},{"type":"file","path":"%s","exists":true}]},{"role":"lane","evidence":["%s"]}]}' "$DORI_DOCK_HOME/owner" "$DORI_DOCK_HOME/t/attachments/unindexed.txt" "$DORI_DOCK_HOME/t/attachments/redirect" "$DORI_DOCK_HOME/proof" ;;
 U) printf '{"api":1,"thread":{"id":"U"},"messages":[]}' ;;
 *) exit 1 ;;
esac
`), 0700))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m := Manifest{App: App{"dori-dock", "chat@1"}, Env: map[string]string{"DORI_DOCK_HOME": home, "DORI_DOCK_BIN": bin}}
	c := connection{manifest: m, pending: map[string]pendingCall{
		"first": {access: m.scope(ctx, getParams{threadRef: threadRef{"t", "T"}})},
		"other": {access: m.scope(ctx, getParams{threadRef: threadRef{"t", "U"}})},
	}}
	request := func(id, path string) frame {
		data, err := json.Marshal(importParams{CallID: id, Path: path})
		check(t, err)
		return c.importReply(ctx, f.cfg.Store, frame{Method: "blobs.importPath", Params: data})
	}
	if reply := request("first", proof); reply.Error != nil {
		t.Fatal(reply.Error)
	} else {
		var b blobs.Blob
		check(t, json.Unmarshal(reply.Result, &b))
		if b.Name != "proof" || b.Size != 6 {
			t.Fatal(b)
		}
	}
	for _, p := range []string{owner, link, unindexed, unreported, filepath.Join(home, "other", "attachments", "file")} {
		if request("first", p).Error == nil {
			t.Error("unauthorized path accepted", p)
		}
	}
	if request("other", proof).Error == nil {
		t.Fatal("allow-set shared between concurrent calls")
	}
	c.resolve(frame{ID: "first"})
	if request("first", proof).Error == nil {
		t.Fatal("allow-set survived reply")
	}
	var n int
	check(t, f.cfg.Registry.DB().QueryRow("SELECT count(*) FROM blobs").Scan(&n))
	if n != 1 {
		t.Fatal("unexpected files stored", n)
	}
}
