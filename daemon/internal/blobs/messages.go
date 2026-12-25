package blobs

import "fmt"

// MessageFile is a file at one position of a message. Its Blob carries the name used in that message.
type MessageFile struct {
	Position int
	Blob     Blob
}

// MapMessageFile records that a stored blob is the file at a position of a message.
// The first mapping of a position wins, so a file stays what it was when the message was first seen.
// It returns ErrNotFound if the blob is not stored.
func (s *Store) MapMessageFile(app, space, thread, messageID string, position int, sha, name string) error {
	// The no-op update makes an existing mapping count as a row, so zero rows means an unknown blob.
	return s.mapFile("sha256 = message_files.sha256", app, space, thread, messageID, position, sha, name)
}

// MapSentFile is MapMessageFile for the sender of a message, who knows the real name: a refresh that saw
// the message first may have recorded the name of the outbox copy. A different file keeps its mapping.
func (s *Store) MapSentFile(app, space, thread, messageID string, position int, sha, name string) error {
	return s.mapFile("name = CASE sha256 WHEN excluded.sha256 THEN excluded.name ELSE name END",
		app, space, thread, messageID, position, sha, name)
}

func (s *Store) mapFile(onConflict, app, space, thread, messageID string, position int, sha, name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	result, err := s.db.Exec(`
		INSERT INTO message_files (app, space, thread, message_id, position, sha256, name)
		SELECT ?, ?, ?, ?, ?, sha256, ? FROM blobs WHERE sha256 = ?
		ON CONFLICT (app, space, thread, message_id, position) DO UPDATE SET `+onConflict,
		app, space, thread, messageID, position, name, sha)
	if err != nil {
		return fmt.Errorf("map message file: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("map message file: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// MessageFiles returns a message's mapped files ordered by position, or none if it has no mapping.
func (s *Store) MessageFiles(app, space, thread, messageID string) ([]MessageFile, error) {
	rows, err := s.db.Query(`
		SELECT m.position, b.sha256, b.size, m.name, b.mime
		FROM message_files m JOIN blobs b ON b.sha256 = m.sha256
		WHERE m.app = ? AND m.space = ? AND m.thread = ? AND m.message_id = ?
		ORDER BY m.position`,
		app, space, thread, messageID)
	if err != nil {
		return nil, fmt.Errorf("list message files: %w", err)
	}
	defer rows.Close()

	var files []MessageFile
	for rows.Next() {
		var file MessageFile
		if err := rows.Scan(&file.Position, &file.Blob.SHA256, &file.Blob.Size, &file.Blob.Name, &file.Blob.MIME); err != nil {
			return nil, fmt.Errorf("read message file: %w", err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list message files: %w", err)
	}
	return files, nil
}
