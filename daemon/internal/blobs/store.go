// Package blobs keeps files under their SHA-256 and remembers which messages they belong to.
package blobs

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxSize is the largest file the store accepts, in bytes.
const MaxSize = 200 << 20

const defaultMIME = "application/octet-stream"

var (
	ErrTooLarge = errors.New("blobs: file exceeds the size limit")
	ErrNotFound = errors.New("blobs: unknown file")
	// ErrInvalidName rejects names that are not a single path element on every platform
	// or contain control characters, because callers write blobs back to disk under their name.
	ErrInvalidName = errors.New("blobs: invalid file name")
)

const schema = `
CREATE TABLE IF NOT EXISTS blobs (
	sha256     TEXT PRIMARY KEY,
	size       INTEGER NOT NULL,
	name       TEXT NOT NULL,
	mime       TEXT NOT NULL,
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE TABLE IF NOT EXISTS message_files (
	app        TEXT NOT NULL,
	space      TEXT NOT NULL,
	thread     TEXT NOT NULL,
	message_id TEXT NOT NULL,
	position   INTEGER NOT NULL,
	sha256     TEXT NOT NULL REFERENCES blobs (sha256),
	name       TEXT NOT NULL,
	PRIMARY KEY (app, space, thread, message_id, position)
);
CREATE TABLE IF NOT EXISTS outbox_files (
	app        TEXT NOT NULL,
	space      TEXT NOT NULL,
	send_key   TEXT NOT NULL,
	position   INTEGER NOT NULL,
	sha256     TEXT NOT NULL REFERENCES blobs (sha256),
	name       TEXT NOT NULL,
	thread     TEXT, -- NULL, like message_id, until the send returns
	message_id TEXT,
	PRIMARY KEY (app, space, send_key, position)
);
CREATE INDEX IF NOT EXISTS outbox_files_message ON outbox_files (app, space, thread, message_id);`

// Blob describes a stored file. Its JSON form is the wire contract's blob.
type Blob struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
}

// Store is safe for concurrent use.
type Store struct {
	db   *sql.DB
	root string
}

// Open prepares the blob tables in db and the file tree under dir.
func Open(db *sql.DB, dir string) (*Store, error) {
	root := filepath.Join(dir, "sha256")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create blob directory: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("create blob tables: %w", err)
	}
	if _, err := db.Exec(lowercaseOutbox); err != nil {
		return nil, fmt.Errorf("migrate outbox files: %w", err)
	}
	return &Store{db: db, root: root}, nil
}

// Put stores everything r yields. Content that is already stored keeps its first type. The returned Blob
// carries the given name: names belong to uploads and messages, not to content.
func (s *Store) Put(r io.Reader, name, mimeType string) (Blob, error) {
	if err := validateName(name); err != nil {
		return Blob{}, err
	}
	if mimeType == "" {
		mimeType = defaultMIME
	}
	sum, size, err := s.writeFile(r)
	if err != nil {
		return Blob{}, err
	}
	// The row comes after the file, so a listed blob always has its content.
	_, err = s.db.Exec(
		`INSERT INTO blobs (sha256, size, name, mime) VALUES (?, ?, ?, ?) ON CONFLICT (sha256) DO NOTHING`,
		sum, size, name, mimeType)
	if err != nil {
		return Blob{}, fmt.Errorf("record blob %s: %w", sum, err)
	}
	blob, err := s.lookup(sum)
	blob.Name = name
	return blob, err
}

// ImportPath copies a regular file from this Mac into the store.
func (s *Store) ImportPath(path string) (Blob, error) {
	// Checked before opening, because opening a FIFO blocks.
	info, err := os.Stat(path)
	if err != nil {
		return Blob{}, fmt.Errorf("import file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return Blob{}, fmt.Errorf("import %s: not a regular file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return Blob{}, fmt.Errorf("import file: %w", err)
	}
	defer file.Close()
	return s.Put(file, CleanName(filepath.Base(path)), mime.TypeByExtension(filepath.Ext(path)))
}

// Get returns a blob and its open file, which the caller closes.
func (s *Store) Get(sha string) (Blob, *os.File, error) {
	blob, err := s.lookup(sha)
	if err != nil {
		return Blob{}, nil, err
	}
	file, err := os.Open(s.path(blob.SHA256))
	if err != nil {
		return Blob{}, nil, fmt.Errorf("open blob: %w", err)
	}
	return blob, file, nil
}

func (s *Store) lookup(sha string) (Blob, error) {
	blob := Blob{SHA256: sha}
	err := s.db.QueryRow(`SELECT size, name, mime FROM blobs WHERE sha256 = ?`, sha).
		Scan(&blob.Size, &blob.Name, &blob.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return Blob{}, ErrNotFound
	}
	if err != nil {
		return Blob{}, fmt.Errorf("look up blob %s: %w", sha, err)
	}
	return blob, nil
}

func (s *Store) path(sha string) string {
	return filepath.Join(s.root, sha[:2], sha)
}

// writeFile makes the content visible under its hash only once it is complete and on disk.
func (s *Store) writeFile(r io.Reader) (sum string, size int64, err error) {
	// The hash, and so the final directory, is unknown until the end; root is on the same volume.
	temp, err := os.CreateTemp(s.root, ".upload-*")
	if err != nil {
		return "", 0, fmt.Errorf("create temporary blob: %w", err)
	}
	defer func() {
		if err != nil {
			temp.Close()
			os.Remove(temp.Name())
		}
	}()

	hash := sha256.New()
	size, err = io.Copy(io.MultiWriter(temp, hash), io.LimitReader(r, MaxSize+1))
	if err != nil {
		return "", 0, fmt.Errorf("write blob: %w", err)
	}
	if size > MaxSize {
		return "", 0, ErrTooLarge
	}
	if err = temp.Sync(); err != nil {
		return "", 0, fmt.Errorf("sync blob: %w", err)
	}
	if err = temp.Close(); err != nil {
		return "", 0, fmt.Errorf("close blob: %w", err)
	}

	sum = hex.EncodeToString(hash.Sum(nil))
	path := s.path(sum)
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", 0, fmt.Errorf("create blob directory: %w", err)
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return "", 0, fmt.Errorf("publish blob: %w", err)
	}
	for _, dir := range []string{filepath.Dir(path), s.root} {
		if err = syncDir(dir); err != nil {
			return "", 0, err
		}
	}
	return sum, size, nil
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open blob directory: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync blob directory: %w", err)
	}
	return nil
}

func forbidden(r rune) bool { return r == '/' || r == '\\' || unicode.IsControl(r) }

// CleanName replaces what a name cannot contain, for files whose name on this Mac has it.
func CleanName(name string) string {
	return strings.Map(func(r rune) rune {
		if forbidden(r) {
			return '_'
		}
		return r
	}, name)
}

// ValidName reports whether name can be stored.
func ValidName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsFunc(name, forbidden) && utf8.ValidString(name)
}

func validateName(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("%w: %q", ErrInvalidName, name)
	}
	return nil
}
