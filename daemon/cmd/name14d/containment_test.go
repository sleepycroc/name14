package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func (f sharingFixture) attachments(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(f.dock, "t", "attachments")
	check(t, os.MkdirAll(dir, 0700))
	return dir
}

// parentPath spells the outside file as a descendant of the attachments
// directory. filepath.Join would clean the ".." elements away.
func (f sharingFixture) parentPath(t *testing.T) string {
	t.Helper()
	dir := f.attachments(t)
	rel, err := filepath.Rel(dir, f.path)
	check(t, err)
	return dir + string(filepath.Separator) + rel
}

func (f sharingFixture) symlink(t *testing.T) string {
	t.Helper()
	link := filepath.Join(f.attachments(t), "linked.txt")
	check(t, os.Symlink(f.path, link))
	return link
}

// replaceIndex swaps in a complete index, so the CLI never reads a partial line.
func (f sharingFixture) replaceIndex(paths ...string) error {
	var data bytes.Buffer
	lines := json.NewEncoder(&data)
	for _, path := range paths {
		if err := lines.Encode(fields{"path": path}); err != nil {
			return err
		}
	}
	next := filepath.Join(f.dock, "index.next")
	return errors.Join(os.WriteFile(next, data.Bytes(), 0600),
		os.Rename(next, filepath.Join(f.dock, "t", "attachments", ".index.jsonl")))
}

// checkReported proves that the CLI offers every path as an existing file;
// otherwise a history without blobs would say nothing about containment.
func (f sharingFixture) checkReported(t *testing.T, paths ...string) {
	t.Helper()
	out, err := exec.CommandContext(f.ctx, f.bin, "api", "messages", "--dori", "t", "--thread", sharingID).Output()
	check(t, err)
	var history struct {
		Messages []struct {
			Segments []struct {
				Type, Path string
				Exists     bool
			}
		}
	}
	check(t, json.Unmarshal(out, &history))
	reported := map[string]bool{}
	for _, msg := range history.Messages {
		for _, s := range msg.Segments {
			if s.Type == "file" && s.Exists {
				reported[s.Path] = true
			}
		}
	}
	for _, path := range paths {
		if !reported[path] {
			t.Fatalf("CLI did not report %s: %s", path, out)
		}
	}
}

func (f sharingFixture) checkContained(t *testing.T, path string) {
	t.Helper()
	check(t, f.replaceIndex(path))
	f.send(t, path)
	f.checkReported(t, path)
	f.path = path
	f.checkHistory(t, f.get(10), "owner")
	f.checkPrivate(t)
}

func TestRealDoriDockIndexedOutsidePathStaysPrivate(t *testing.T) {
	t.Run("absolute", func(t *testing.T) {
		f := newSharingFixture(t, "outside.txt")
		f.attachments(t)
		f.checkContained(t, f.path)
	})
	t.Run("parent elements", func(t *testing.T) {
		f := newSharingFixture(t, "outside.txt")
		f.checkContained(t, f.parentPath(t))
	})
}

func TestRealDoriDockIndexedSymlinkToOutsideStaysPrivate(t *testing.T) {
	f := newSharingFixture(t, "outside.txt")
	f.checkContained(t, f.symlink(t))
}

func TestRealDoriDockOutsideFilesStayPrivateDuringIndexRewrite(t *testing.T) {
	f := newSharingFixture(t, "outside.txt")
	paths := []string{f.path, f.parentPath(t), f.symlink(t)}
	check(t, f.replaceIndex(paths...))
	f.send(t, strings.Join(paths, "\n"))
	f.checkReported(t, paths...)

	stop, rewritten := make(chan struct{}), make(chan error, 1)
	rewrites := 0
	go func() {
		for {
			select {
			case <-stop:
				rewritten <- nil
				return
			default:
			}
			// Alternate, so the readers of one request can see different indexes.
			if err := errors.Join(f.replaceIndex(), f.replaceIndex(paths...)); err != nil {
				rewritten <- err
				return
			}
			rewrites++
		}
	}()
	var reads [8]*httptest.ResponseRecorder
	var group sync.WaitGroup
	for i := range reads {
		group.Go(func() { reads[i] = f.get(10) })
	}
	group.Wait()
	close(stop)
	check(t, <-rewritten)
	for _, w := range append(reads[:], f.get(10)) {
		for _, path := range paths {
			f.path = path
			f.checkHistory(t, w, "owner")
		}
	}
	f.checkPrivate(t)
	t.Logf("%d concurrent reads during %d index rewrites", len(reads), rewrites)
}
