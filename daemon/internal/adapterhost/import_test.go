package adapterhost

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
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
	managed := filepath.Join(dir, "managed.txt")
	loose := filepath.Join(dir, "loose.txt")
	unreported := filepath.Join(dir, "unreported.txt")
	for _, path := range []string{managed, loose, unreported} {
		check(t, os.WriteFile(path, []byte(filepath.Base(path)), 0600))
	}
	file := func(path string, managed bool) map[string]any {
		return map[string]any{"type": "file", "path": path, "exists": true, "managed": managed}
	}
	history := func(name, directory string, messages ...map[string]any) {
		data, err := json.Marshal(map[string]any{"api": 1, "thread": map[string]string{"id": name}, "attachmentsDirectory": directory, "messages": messages})
		check(t, err)
		check(t, os.WriteFile(filepath.Join(home, name+".json"), data, 0600))
	}
	lane := map[string]any{"id": "2", "role": "lane", "evidence": []string{proof, loose}}
	// The redirect is reported as a copy, as if it had replaced one just after the CLI looked.
	history("T", dir, map[string]any{"id": "1", "role": "owner", "segments": []any{file(owner, false), file(loose, false), file(link, true), file(managed, true)}}, lane)
	history("U", dir)
	history("old", "", lane) // A dori-dock from before attachmentsDirectory.
	bin := filepath.Join(home, "test-cli")
	check(t, os.WriteFile(bin, []byte("#!/bin/sh\ntest \"$1 $2 $3 $4 $5\" = \"api messages --dori t --thread\" && cat \"$DORI_DOCK_HOME/$6.json\"\n"), 0700))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m := Manifest{App: App{"dori-dock", "chat@1"}, Env: map[string]string{"DORI_DOCK_HOME": home, "DORI_DOCK_BIN": bin}}
	c := connection{manifest: m, pending: map[string]pendingCall{
		"first": {access: m.scope(ctx, getParams{threadRef: threadRef{"t", "T"}})},
		"other": {access: m.scope(ctx, getParams{threadRef: threadRef{"t", "U"}})},
		"old":   {access: m.scope(ctx, getParams{threadRef: threadRef{"t", "old"}})},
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
	if reply := request("first", managed); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	for _, p := range []string{owner, link, loose, unreported, filepath.Join(home, "other", "attachments", "file")} {
		if request("first", p).Error == nil {
			t.Error("unauthorized path accepted", p)
		}
	}
	if request("other", proof).Error == nil {
		t.Fatal("allow-set shared between concurrent calls")
	}
	if request("old", proof).Error == nil {
		t.Fatal("file shared without knowing dori-dock's own directory")
	}
	c.resolve(frame{ID: "first"})
	if request("first", proof).Error == nil {
		t.Fatal("allow-set survived reply")
	}
	var n int
	check(t, f.cfg.Registry.DB().QueryRow("SELECT count(*) FROM blobs").Scan(&n))
	if n != 2 {
		t.Fatal("unexpected files stored", n)
	}
}

func TestRelativeEvidenceGrantsStayInTheWorkingDirectory(t *testing.T) {
	f := setup(t)
	home := f.cfg.Home
	project := filepath.Join(home, "project")
	attachments := filepath.Join(project, "t", "attachments")
	check(t, os.MkdirAll(attachments, 0700))
	for _, path := range []string{"outside.txt", "project/report.txt", "project/owner.txt", "project/t/attachments/loose.txt"} {
		check(t, os.WriteFile(filepath.Join(home, path), []byte(path), 0600))
	}
	check(t, os.Symlink(filepath.Join(home, "outside.txt"), filepath.Join(project, "link.txt")))
	message := func(role string, evidence ...string) map[string]any {
		var files []any
		for i, value := range evidence {
			files = append(files, map[string]any{"index": i, "path": filepath.Join(project, value), "exists": true, "managed": false})
		}
		return map[string]any{"id": role, "role": role, "evidence": evidence, "evidenceFiles": files}
	}
	for thread, directory := range map[string]string{"T": project, "old": ""} {
		data, err := json.Marshal(map[string]any{
			"api": 1, "thread": map[string]string{"id": thread}, "attachmentsDirectory": attachments, "workingDirectory": directory,
			"messages": []any{message("lane", "report.txt", "../outside.txt", "link.txt", "t/attachments/loose.txt"), message("owner", "owner.txt")},
		})
		check(t, err)
		check(t, os.WriteFile(filepath.Join(home, thread+".json"), data, 0600))
	}
	bin := filepath.Join(home, "test-cli")
	check(t, os.WriteFile(bin, []byte("#!/bin/sh\ncat \"$DORI_DOCK_HOME/$6.json\"\n"), 0700))
	m := Manifest{App: App{"dori-dock", "chat@1"}, Env: map[string]string{"DORI_DOCK_HOME": home, "DORI_DOCK_BIN": bin}}
	c := connection{manifest: m, pending: map[string]pendingCall{}}
	allowed := func(thread, path string) bool {
		_, err := c.importAllowed(t.Context(), f.cfg.Store, importParams{Path: filepath.Join(project, path), threadRef: threadRef{"t", thread}})
		return err == nil
	}
	if !allowed("T", "report.txt") {
		t.Error("file in the working directory refused")
	}
	for _, path := range []string{"../outside.txt", "link.txt", "t/attachments/loose.txt", "owner.txt"} {
		if allowed("T", path) {
			t.Errorf("%s shared", path)
		}
	}
	if allowed("old", "report.txt") {
		t.Error("file shared without a known working directory")
	}
}

// Every way to name a file, with every spelling of its path, must reach the same decision.
func TestGrantsDoNotDependOnTheSpellingOfAPath(t *testing.T) {
	f := setup(t)
	home, err := filepath.EvalSymlinks(f.cfg.Home)
	check(t, err)
	real, alias := filepath.Join(home, "real"), filepath.Join(home, "alias")
	check(t, os.MkdirAll(filepath.Join(real, "attachments", "copy"), 0700))
	check(t, os.Symlink(real, alias))
	for _, name := range []string{"attachments/copy/sent.txt", "attachments/copy/sibling.txt", "report.txt", "private.txt"} {
		check(t, os.WriteFile(filepath.Join(real, name), []byte(name), 0600))
	}
	spellings := []string{real, alias}
	if upper := filepath.Join(home, "REAL"); sameFile(upper, real) {
		spellings = append(spellings, upper)
	}
	if data := "/System/Volumes/Data" + real; sameFile(data, real) {
		spellings = append(spellings, data)
	}
	segment := func(path string, managed bool) map[string]any {
		return map[string]any{"segments": []any{map[string]any{"type": "file", "path": path, "exists": true, "managed": managed}}}
	}
	evidence := func(value, path string) map[string]any {
		return map[string]any{"evidence": []string{value}, "evidenceFiles": []any{map[string]any{"index": 0, "path": path, "exists": true, "managed": false}}}
	}
	routes := map[string]func(root, name string) map[string]any{
		"segment": func(root, name string) map[string]any { return segment(filepath.Join(root, name), false) },
		"full path": func(root, name string) map[string]any {
			return evidence(filepath.Join(root, name), filepath.Join(root, name))
		},
		"file URL": func(root, name string) map[string]any {
			return evidence("file://"+filepath.Join(root, name), filepath.Join(root, name))
		},
		"relative evidence": func(root, name string) map[string]any { return evidence(name, filepath.Join(root, name)) },
	}
	bin := filepath.Join(home, "test-cli")
	check(t, os.WriteFile(bin, []byte("#!/bin/sh\ncat \"$DORI_DOCK_HOME/history.json\"\n"), 0700))
	c := connection{manifest: Manifest{App: App{"dori-dock", "chat@1"}, Env: map[string]string{"DORI_DOCK_HOME": home, "DORI_DOCK_BIN": bin}}}
	shared := func(store, path string, messages ...map[string]any) bool {
		t.Helper()
		var list []any
		for i, message := range messages {
			message["id"] = strconv.Itoa(i)
			if message["role"] == nil {
				message["role"] = "lane"
			}
			list = append(list, message)
		}
		data, err := json.Marshal(map[string]any{
			"api": 1, "thread": map[string]string{"id": "T"}, "messages": list,
			"attachmentsDirectory": filepath.Join(store, "attachments"), "workingDirectory": filepath.Dir(filepath.Dir(path)),
		})
		check(t, err)
		check(t, os.WriteFile(filepath.Join(home, "history.json"), data, 0600))
		_, err = c.importAllowed(t.Context(), f.cfg.Store, importParams{Path: path, threadRef: threadRef{"t", "T"}})
		return err == nil
	}
	for _, store := range spellings {
		for _, root := range spellings {
			for route, message := range routes {
				t.Run(fmt.Sprintf("%s store=%s file=%s", route, strings.TrimPrefix(store, home), strings.TrimPrefix(root, home)), func(t *testing.T) {
					if name := "attachments/copy/sibling.txt"; shared(store, filepath.Join(root, name), message(root, name)) {
						t.Error("a file beside a copy was shared")
					}
					if name := "report.txt"; !shared(store, filepath.Join(root, name), message(root, name)) {
						t.Error("a file that a lane named was refused")
					}
				})
			}
			owner := segment(filepath.Join(store, "private.txt"), false)
			owner["role"] = "owner"
			if path := filepath.Join(root, "private.txt"); shared(store, path, owner, segment(path, false)) {
				t.Errorf("the owner's %s was shared as %s", store, root)
			}
		}
		// A profile directory that is itself a link is refused.
		if path := filepath.Join(store, "attachments/copy/sent.txt"); shared(store, path, segment(path, true)) == (store == alias) {
			t.Errorf("wrong decision for the copy in %s", store)
		}
	}
}

func TestUnreadableAttachmentsDirectorySharesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	parent := t.TempDir()
	attachments := filepath.Join(parent, "locked", "attachments")
	check(t, os.MkdirAll(attachments, 0700))
	report := filepath.Join(parent, "report.txt")
	check(t, os.WriteFile(report, []byte("report"), 0600))
	check(t, os.Chmod(filepath.Dir(attachments), 0))
	t.Cleanup(func() { check(t, os.Chmod(filepath.Dir(attachments), 0700)) })
	if _, err := history.Inside(attachments, report); err == nil {
		t.Error("a directory that cannot be read was taken for being elsewhere")
	}
	if inside, err := history.Inside(filepath.Join(parent, "gone"), report); err != nil || inside {
		t.Errorf("missing directory: %v %v", inside, err)
	}
}

func sameFile(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

func TestConfinedImportFollowsLinksBeforeItDecides(t *testing.T) {
	f := setup(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "copy")
	check(t, os.WriteFile(file, []byte("local"), 0600))
	outside := filepath.Join(t.TempDir(), "other")
	check(t, os.WriteFile(outside, []byte("unshared"), 0600))
	check(t, os.Symlink(outside, filepath.Join(dir, "out")))
	check(t, os.Symlink(file, filepath.Join(dir, "in")))
	for path, want := range map[string]bool{
		file: true, filepath.Join(dir, "in"): true, outside: false, filepath.Join(dir, "out"): false, filepath.Join(dir, "gone"): false, dir: false, dir + "-other/copy": false,
	} {
		if _, err := importConfined(f.cfg.Store, dir, path); (err == nil) != want {
			t.Errorf("%s: %v", path, err)
		}
	}
}
