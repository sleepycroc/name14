package blobs_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	_ "modernc.org/sqlite"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

func TestPutThenGetReturnsTheSameContent(t *testing.T) {
	store, dir := openStore(t)
	const content = "hello blob"

	put, err := store.Put(strings.NewReader(content), "note.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}

	want := blobs.Blob{SHA256: hashOf(content), Size: int64(len(content)), Name: "note.txt", MIME: "text/plain"}
	if put != want {
		t.Errorf("Put = %+v, want %+v", put, want)
	}
	got, file, err := store.Get(want.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || string(body) != content {
		t.Errorf("Get = %+v %q, want %+v %q", got, body, want, content)
	}
	assertFiles(t, dir, filepath.Join("sha256", want.SHA256[:2], want.SHA256))
}

func TestConcurrentIdenticalPutsShareOneFileButKeepTheirNames(t *testing.T) {
	store, dir := openStore(t)
	first, err := store.Put(strings.NewReader("same"), "first.txt", "text/plain")
	if err != nil {
		t.Fatal(err)
	}

	second := first
	second.Name = "second.bin"
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			again, err := store.Put(strings.NewReader("same"), "second.bin", "application/pdf")
			if err != nil || again != second {
				t.Errorf("Put = %+v, %v, want %+v", again, err, second)
			}
		})
	}
	wg.Wait()

	assertFiles(t, dir, filepath.Join("sha256", first.SHA256[:2], first.SHA256))
}

func TestPutLeavesNothingBehindWhenTheReaderFails(t *testing.T) {
	store, dir := openStore(t)
	broken := errors.New("connection lost")

	_, err := store.Put(io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(broken)), "a.txt", "text/plain")

	if !errors.Is(err, broken) {
		t.Errorf("err = %v, want %v", err, broken)
	}
	assertFiles(t, dir)
	if _, _, err := store.Get(hashOf("partial")); !errors.Is(err, blobs.ErrNotFound) {
		t.Errorf("Get partial content: err = %v, want ErrNotFound", err)
	}
}

func TestPutEnforcesTheSizeLimit(t *testing.T) {
	store, dir := openStore(t)

	if _, err := store.Put(zeros(blobs.MaxSize+1), "big", ""); !errors.Is(err, blobs.ErrTooLarge) {
		t.Errorf("over the limit: err = %v, want ErrTooLarge", err)
	}
	assertFiles(t, dir)
	if blob, err := store.Put(zeros(blobs.MaxSize), "big", ""); err != nil || blob.Size != blobs.MaxSize {
		t.Errorf("at the limit: Put = %+v, %v", blob, err)
	}
}

func TestPutRejectsNamesThatAreNotOnePathElement(t *testing.T) {
	store, _ := openStore(t)
	for _, name := range []string{"", ".", "..", "../evil", "a/b", "a\x00b", "\xff"} {
		if _, err := store.Put(strings.NewReader("x"), name, ""); !errors.Is(err, blobs.ErrInvalidName) {
			t.Errorf("name %q: err = %v, want ErrInvalidName", name, err)
		}
	}
}

func TestImportPathCopiesTheFile(t *testing.T) {
	store, _ := openStore(t)
	source := filepath.Join(t.TempDir(), "사진.png")
	if err := os.WriteFile(source, []byte("pixels"), 0o600); err != nil {
		t.Fatal(err)
	}

	blob, err := store.ImportPath(source)
	if err != nil {
		t.Fatal(err)
	}

	if want := (blobs.Blob{SHA256: hashOf("pixels"), Size: 6, Name: "사진.png", MIME: "image/png"}); blob != want {
		t.Errorf("ImportPath = %+v, want %+v", blob, want)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	_, file, err := store.Get(blob.SHA256)
	if err != nil {
		t.Fatalf("Get after the source is gone: %v", err)
	}
	file.Close()
}

func TestImportPathReplacesCharactersNamesCannotContain(t *testing.T) {
	store, _ := openStore(t)
	source := filepath.Join(t.TempDir(), "a\\b\n.txt")
	if err := os.WriteFile(source, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	blob, err := store.ImportPath(source)

	if err != nil || blob.Name != "a_b_.txt" {
		t.Errorf("ImportPath = %+v, %v", blob, err)
	}
}

func TestImportPathRejectsWhatIsNotAFile(t *testing.T) {
	store, _ := openStore(t)
	dir := t.TempDir()

	if _, err := store.ImportPath(filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v, want ErrNotExist", err)
	}
	if _, err := store.ImportPath(dir); err == nil {
		t.Error("directory: err = nil")
	}
}

func TestMessageFilesKeepTheirOwnNamesInOrder(t *testing.T) {
	store, _ := openStore(t)
	a := mustPut(t, store, "a", "stored-a.txt")
	b := mustPut(t, store, "b", "stored-b.txt")
	mapFile := func(thread, message string, position int, blob blobs.Blob, name string) {
		t.Helper()
		if err := store.MapMessageFile("dori", "work", thread, message, position, blob.SHA256, name); err != nil {
			t.Fatal(err)
		}
	}

	mapFile("t1", "m1", 3, a, "later.txt")
	mapFile("t1", "m1", 0, b, "earlier.txt")
	mapFile("t1", "m1", 0, a, "replacement.txt") // The first mapping of a position wins.
	mapFile("t1", "m2", 0, a, "other-message.txt")
	mapFile("t2", "m1", 0, a, "other-thread.txt")

	got, err := store.MessageFiles("dori", "work", "t1", "m1")
	if err != nil {
		t.Fatal(err)
	}
	a.Name, b.Name = "later.txt", "earlier.txt"
	if want := []blobs.MessageFile{{Position: 0, Blob: b}, {Position: 3, Blob: a}}; !reflect.DeepEqual(got, want) {
		t.Errorf("MessageFiles = %+v, want %+v", got, want)
	}
}

func TestMapMessageFileRejectsAnUnknownBlob(t *testing.T) {
	store, _ := openStore(t)

	err := store.MapMessageFile("dori", "work", "t1", "m1", 0, hashOf("never stored"), "a.txt")

	if !errors.Is(err, blobs.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestReopeningKeepsBlobsAndMessageFiles(t *testing.T) {
	db, dir := openDB(t), t.TempDir()
	store, err := blobs.Open(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	blob := mustPut(t, store, "kept", "kept.txt")
	if err := store.MapMessageFile("dori", "work", "t1", "m1", 0, blob.SHA256, blob.Name); err != nil {
		t.Fatal(err)
	}

	reopened, err := blobs.Open(db, dir)
	if err != nil {
		t.Fatal(err)
	}

	files, err := reopened.MessageFiles("dori", "work", "t1", "m1")
	if want := []blobs.MessageFile{{Blob: blob}}; err != nil || !reflect.DeepEqual(files, want) {
		t.Errorf("MessageFiles = %+v, %v, want %+v", files, err, want)
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "registry.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func openStore(t *testing.T) (*blobs.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := blobs.Open(openDB(t), dir)
	if err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func mustPut(t *testing.T, store *blobs.Store, content, name string) blobs.Blob {
	t.Helper()
	blob, err := store.Put(strings.NewReader(content), name, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	return blob
}

// assertFiles checks that dir holds exactly the given files, temporary ones included.
func assertFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	var got []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		got = append(got, relative)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func hashOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func zeros(size int64) io.Reader {
	return io.LimitReader(zeroReader{}, size)
}
