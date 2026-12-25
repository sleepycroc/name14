package adapter_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
)

func TestOwnerUploadNeverImportsSameNamedTextReference(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DORI_DOCK_HOME", home)
	upload := filepath.Join(home, "0-proof.txt")
	if err := os.WriteFile(upload, []byte("uploaded"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "work", "attachments", "previous", "0-proof.txt")
	if err := os.MkdirAll(filepath.Dir(other), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("not uploaded"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	fake.answer("send", `{"api":1,"messageId":"`+key+`","threadId":"4F0C2B9A","status":"working"}`)
	fake.answer("messages", messagesLine(marshal(t, object{
		"createdAt": "2026-12-25T00:00:00Z", "id": key, "role": "owner", "source": "text",
		"segments": []object{{"type": "file", "path": other, "exists": true}}, "evidence": []string{},
	})))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	h.result("threads.send", object{"space": "work", "text": other, "source": "text", "attachmentPaths": []string{upload}, "idempotencyKey": key})
	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})
	if len(h.importedPaths()) != 0 {
		t.Fatal("owner caused an import", h.importedPaths())
	}
	for _, seg := range got["messages"].([]any)[0].(object)["segments"].([]any) {
		part := seg.(object)
		if part["type"] == "file" && part["blob"].(object)["sha256"] != fmt.Sprintf("%x", sha256.Sum256([]byte("uploaded"))) {
			t.Fatal("unexpected file", part)
		}
	}
}

func TestOwnerTextNeverRequestsAnImport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DORI_DOCK_HOME", home)
	proof := filepath.Join(home, "synthetic.txt")
	if err := os.WriteFile(proof, []byte("not shared"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	// These are only strings in fake CLI output. Never open them in the test host.
	paths := []string{"/etc/hosts", "~/.ssh/id_ed25519", proof}
	var parts []object
	for _, path := range paths {
		parts = append(parts, object{"type": "file", "path": path, "exists": true})
	}
	fake.answer("messages", messagesLine(marshal(t, object{
		"createdAt": "2026-12-25T00:00:00Z", "id": key, "role": "owner", "source": "text",
		"segments": parts, "evidence": []string{proof},
	})))
	h, w := startAdapter(t, fake, adapter.DefaultTiming)
	h.setImporter(func(string) (object, object) { return nil, object{"code": "bad_request", "message": "forbidden"} })
	w.emit(t, changedLine)
	receive(t, h.events, "changed")
	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})
	if len(h.importedPaths()) != 0 {
		t.Errorf("owner caused %d import requests", len(h.importedPaths()))
	}
	checkStrings(t, got, paths)
}
