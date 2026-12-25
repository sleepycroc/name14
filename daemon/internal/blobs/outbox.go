package blobs

import "fmt"

// lowercaseOutbox rewrites rows from before keys and message ids were stored in lowercase. Of several spellings
// of one key, only the last in byte order stays, which is the lowercase one if there is one.
const lowercaseOutbox = `
DELETE FROM outbox_files WHERE EXISTS (
	SELECT 1 FROM outbox_files other
	WHERE other.app = outbox_files.app AND other.space = outbox_files.space
		AND lower(other.send_key) = lower(outbox_files.send_key) AND other.send_key > outbox_files.send_key
);
UPDATE outbox_files SET send_key = lower(send_key) WHERE send_key <> lower(send_key);
UPDATE outbox_files SET message_id = lower(message_id)
WHERE message_id <> lower(message_id)
	AND message_id LIKE '________-____-____-____-____________' AND message_id NOT GLOB '*[^0-9a-fA-F-]*';`

// OutboxFile is a copy of a blob that the daemon put into the outbox for a phone's send.
type OutboxFile struct {
	Key      string // the send's idempotency key in lowercase, which names the directory of the copy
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
// UUIDs are compared in lowercase.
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
