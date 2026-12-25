package blobs_test

import (
	"fmt"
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

// Only what the daemon accepts as a UUID may change; everything else is another tool's own id.
func TestReopeningKeepsOpaqueIDs(t *testing.T) {
	const key = "27908ff6-dfc9-4cff-aa0c-8bbf2139c937"
	for id, want := range map[string]string{
		"27908FF6-DFC9-4CFF-AA0C-8BBF2139C937":   "27908ff6-dfc9-4cff-aa0c-8bbf2139c937",
		"27908fF6-dFC9-4cff-aa0c-8bbf2139c93A":   "27908ff6-dfc9-4cff-aa0c-8bbf2139c93a",
		"27908ff6-dfc9-4cff-aa0c-8bbf2139c937":   "27908ff6-dfc9-4cff-aa0c-8bbf2139c937",
		"ABC-1234-ABCD-ABCD-ABCD-ABCDEF123456":   "ABC-1234-ABCD-ABCD-ABCD-ABCDEF123456",
		"ABCD1234-ABCD-ABCD-ABCD-ABCDEF-23456":   "ABCD1234-ABCD-ABCD-ABCD-ABCDEF-23456",
		"ABCD1234-A-CD-ABCD-ABCD-ABCDEF123456":   "ABCD1234-A-CD-ABCD-ABCD-ABCDEF123456",
		"------------------------------------":   "------------------------------------",
		"ABCD12345-BCD-ABCD-ABCD-ABCDEF123456":   "ABCD12345-BCD-ABCD-ABCD-ABCDEF123456",
		"ABCD1234-ABCD-ABCD-ABCD-ABCDEF12345G":   "ABCD1234-ABCD-ABCD-ABCD-ABCDEF12345G",
		"ABCD1234-ABCD-ABCD-ABCD-ABCDEF12345":    "ABCD1234-ABCD-ABCD-ABCD-ABCDEF12345",
		"ABCD1234-ABCD-ABCD-ABCD-ABCDEF1234567":  "ABCD1234-ABCD-ABCD-ABCD-ABCDEF1234567",
		"{ABCD1234-ABCD-ABCD-ABCD-ABCDEF123456}": "{ABCD1234-ABCD-ABCD-ABCD-ABCDEF123456}",
		"ABCD1234-ABCD-ABCD-ABCD-ABCDEF123456\n": "ABCD1234-ABCD-ABCD-ABCD-ABCDEF123456\n",
		"ABCD1234ABCDABCDABCDABCDEF123456":       "ABCD1234ABCDABCDABCDABCDEF123456",
		"Msg-A":                                  "Msg-A",
	} {
		t.Run(id, func(t *testing.T) {
			if got := blobs.CanonicalID(id); got != want {
				t.Errorf("CanonicalID = %q, want %q", got, want)
			}
			db, dir := openDB(t), t.TempDir()
			store, err := blobs.Open(db, dir)
			if err != nil {
				t.Fatal(err)
			}
			sha := mustPut(t, store, "content", "a.txt").SHA256
			// One send has the id as its message, the other as its key.
			for _, row := range [][2]any{{key, id}, {id, nil}} {
				if _, err := db.Exec(`INSERT INTO outbox_files (app, space, send_key, position, sha256, name, message_id) VALUES ('dori', ?, ?, 0, ?, 'a.txt', ?)`,
					fmt.Sprint(row[1] == nil), row[0], sha, row[1]); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := blobs.Open(db, dir); err != nil {
				t.Fatal(err)
			}

			var message, sendKey string
			if err := db.QueryRow(`SELECT m.message_id, k.send_key FROM outbox_files m, outbox_files k WHERE m.space = 'false' AND k.space = 'true'`).Scan(&message, &sendKey); err != nil {
				t.Fatal(err)
			}
			if message != want || sendKey != want {
				t.Errorf("message %q, key %q, want %q", message, sendKey, want)
			}
		})
	}
}
