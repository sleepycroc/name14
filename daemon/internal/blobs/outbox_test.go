package blobs_test

import (
	"reflect"
	"testing"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

func TestReopeningLowercasesOutboxIDs(t *testing.T) {
	const (
		sent    = "27908ff6-dfc9-4cff-aa0c-8bbf2139c937"
		pending = "7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34"
		opaque  = "4bdfdabc-30ea-4282-89cd-e2e144425dea"
	)
	db, dir := openDB(t), t.TempDir()
	store, err := blobs.Open(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	sha := mustPut(t, store, "content", "a.txt").SHA256
	for _, row := range []struct {
		key, name       string
		position        int
		thread, message any
	}{
		{"27908FF6-DFC9-4CFF-AA0C-8BBF2139C937", "sent.txt", 0, "T1", "27908FF6-DFC9-4CFF-AA0C-8BBF2139C937"},
		// One send that was tried with both spellings.
		{"7D1F0C3E-52A4-4B8E-9C61-0A2F5E8B7D34", "old.txt", 0, nil, nil},
		{"7D1F0C3E-52A4-4B8E-9C61-0A2F5E8B7D34", "old.txt", 1, nil, nil},
		{pending, "new.txt", 0, nil, nil},
		{"4BDFDABC-30EA-4282-89CD-E2E144425DEA", "opaque.txt", 0, "T1", "Msg-A"},
	} {
		if _, err := db.Exec(`INSERT INTO outbox_files (app, space, send_key, position, sha256, name, thread, message_id) VALUES ('dori', 'work', ?, ?, ?, ?, ?, ?)`,
			row.key, row.position, sha, row.name, row.thread, row.message); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		store, err = blobs.Open(db, dir)
		if err != nil {
			t.Fatal(err)
		}
	}

	for message, want := range map[string][]blobs.OutboxFile{
		sent:    {{Key: sent, SHA256: sha, Name: "sent.txt"}},
		pending: {{Key: pending, SHA256: sha, Name: "new.txt"}},
		"Msg-A": {{Key: opaque, SHA256: sha, Name: "opaque.txt"}},
		"msg-a": nil,
	} {
		if got, err := store.OutboxFiles("dori", "work", "T1", message); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v, want %+v", message, got, err, want)
		}
	}
}
