package blobs

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

var uuid = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// IsUUID reports whether id has the text form of a UUID, in either case.
func IsUUID(id string) bool { return uuid.MatchString(id) }

// CanonicalID returns the form in which outbox records keep an id: lowercase for a UUID, because clients and
// tools may spell the same one in either case. Any other id is opaque and stays as it is.
func CanonicalID(id string) string {
	if IsUUID(id) {
		return strings.ToLower(id)
	}
	return id
}

// OutboxFile is a copy of a blob that the daemon put into the outbox for a phone's send.
type OutboxFile struct {
	Key      string // the send's idempotency key in canonical form, which names the directory of the copy
	Position int
	SHA256   string
	Name     string
}

// RecordOutbox remembers the copies of a send, ordered by position, before the message is sent. They replace
// those of an earlier attempt with the same key.
func (s *Store) RecordOutbox(app, space, key string, files []OutboxFile) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("record outbox files: %w", err)
	}
	defer tx.Rollback()
	for _, file := range files {
		if err := validateName(file.Name); err != nil {
			return err
		}
		_, err := tx.Exec(`
			INSERT INTO outbox_files (app, space, send_key, position, sha256, name) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (app, space, send_key, position) DO UPDATE SET sha256 = excluded.sha256, name = excluded.name`,
			app, space, key, file.Position, file.SHA256, file.Name)
		if err != nil {
			return fmt.Errorf("record outbox files: %w", err)
		}
	}
	if _, err := tx.Exec(`DELETE FROM outbox_files WHERE app = ? AND space = ? AND send_key = ? AND position >= ?`,
		app, space, key, len(files)); err != nil {
		return fmt.Errorf("record outbox files: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("record outbox files: %w", err)
	}
	return nil
}

// BindOutbox records which message a send became.
func (s *Store) BindOutbox(app, space, key, thread, messageID string) error {
	_, err := s.db.Exec(`UPDATE outbox_files SET thread = ?, message_id = ? WHERE app = ? AND space = ? AND send_key = ?`,
		thread, messageID, app, space, key)
	if err != nil {
		return fmt.Errorf("bind outbox files: %w", err)
	}
	return nil
}

// OutboxFiles returns the copies a message was sent with, ordered by position, or none if no phone sent it.
// A message can be seen before its send returns; it is then known by the send's key, if the tool uses that.
// The message id is in canonical form.
func (s *Store) OutboxFiles(app, space, thread, messageID string) ([]OutboxFile, error) {
	rows, err := s.db.Query(`
		SELECT send_key, position, sha256, name FROM outbox_files
		WHERE app = ? AND space = ? AND (thread = ? AND message_id = ? OR message_id IS NULL AND send_key = ?)
		ORDER BY position`,
		app, space, thread, messageID, messageID)
	if err != nil {
		return nil, fmt.Errorf("list outbox files: %w", err)
	}
	defer rows.Close()

	var files []OutboxFile
	for rows.Next() {
		var file OutboxFile
		if err := rows.Scan(&file.Key, &file.Position, &file.SHA256, &file.Name); err != nil {
			return nil, fmt.Errorf("read outbox file: %w", err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list outbox files: %w", err)
	}
	return files, nil
}

// canonicalizeOutbox rewrites the ids of records from before they were kept in canonical form.
func canonicalizeOutbox(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Of several spellings of one key only the first here keeps its files, which is the lowercase one if there
	// is one. Mixing their files could give the message some that it was not sent with.
	sends, err := queryIDs(tx, `SELECT DISTINCT app, space, send_key FROM outbox_files ORDER BY send_key DESC`)
	if err != nil {
		return err
	}
	kept := map[[3]string]bool{}
	for _, send := range sends {
		canonical := send
		canonical[2] = CanonicalID(send[2])
		switch {
		case kept[canonical]:
			_, err = tx.Exec(`DELETE FROM outbox_files WHERE app = ? AND space = ? AND send_key = ?`, send[0], send[1], send[2])
		case canonical != send:
			_, err = tx.Exec(`UPDATE outbox_files SET send_key = ? WHERE app = ? AND space = ? AND send_key = ?`, canonical[2], send[0], send[1], send[2])
		}
		if err != nil {
			return err
		}
		kept[canonical] = true
	}
	messages, err := queryIDs(tx, `SELECT DISTINCT '', '', message_id FROM outbox_files WHERE message_id IS NOT NULL`)
	if err != nil {
		return err
	}
	for _, message := range messages {
		if canonical := CanonicalID(message[2]); canonical != message[2] {
			if _, err := tx.Exec(`UPDATE outbox_files SET message_id = ? WHERE message_id = ?`, canonical, message[2]); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// queryIDs returns all rows of a query with an app, a space and an id.
func queryIDs(tx *sql.Tx, query string) ([][3]string, error) {
	rows, err := tx.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids [][3]string
	for rows.Next() {
		var id [3]string
		if err := rows.Scan(&id[0], &id[1], &id[2]); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
