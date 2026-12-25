package adapter_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		"segments": []object{{"type": "file", "path": other, "exists": true, "managed": false}}, "evidence": []string{},
	})))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	h.result("threads.send", object{"space": "work", "text": other, "source": "text", "attachmentPaths": []string{upload}, "idempotencyKey": key})
	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})
	if len(h.importedPaths()) != 0 {
		t.Fatal("owner caused an import", h.importedPaths())
	}
	requireJSON(t, got["messages"].([]any)[0].(object)["segments"], `[{"type":"text","text":"0-proof.txt"}]`)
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
	dir := filepath.Join(home, "work", "attachments")
	unmanaged := filepath.Join(dir, "copy", "loose.txt")
	if err := os.MkdirAll(filepath.Dir(unmanaged), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unmanaged, []byte("not managed"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{"/etc/hosts", "~/.ssh/id_ed25519", proof, unmanaged}
	var parts []object
	for _, path := range paths {
		parts = append(parts, object{"type": "file", "path": path, "exists": true, "managed": false})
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
	requireJSON(t, got["messages"].([]any)[0].(object)["segments"], `[
		{"type":"text","text":"hosts"},{"type":"text","text":"id_ed25519"},
		{"type":"text","text":"synthetic.txt"},{"type":"text","text":"loose.txt"}]`)
}

func TestOwnerAttachmentIsSharedOnlyAsAManagedCopy(t *testing.T) {
	copied := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(copied, []byte("attached on the Mac"), 0600); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	fake.answer("messages", messagesLine(marshal(t, object{
		"createdAt": "2026-12-25T00:00:00Z", "id": key, "role": "owner", "source": "text", "evidence": []string{},
		"segments": []object{
			{"type": "file", "path": copied, "exists": true, "managed": true, "name": "notes.txt"},
			{"type": "file", "path": "/Users/me/.dori-dock/work/attachments/X/gone.txt", "exists": false, "managed": true, "name": "gone.txt"},
		},
	})))
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	got := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})
	blob, _ := storeFile(copied)
	requireJSON(t, got["messages"].([]any)[0].(object)["segments"], marshal(t, []object{
		{"type": "file", "blob": blob}, {"type": "missing_file", "name": "gone.txt"},
	}))
}

func TestRelativeEvidenceIsSharedOnlyFromTheWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "project")
	report, outside := filepath.Join(project, "report.txt"), filepath.Join(home, "outside.txt")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{report, outside} {
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	message := func(id, role string) string {
		return marshal(t, object{
			"createdAt": "2026-12-25T00:00:00Z", "id": id, "role": role, "source": "cli", "segments": []object{},
			"evidence": []string{"report.txt", "all tests passed", "../outside.txt"},
			"evidenceFiles": []object{
				{"index": 0, "path": report, "exists": true, "managed": false},
				{"index": 2, "path": outside, "exists": true, "managed": false},
			},
		})
	}
	history := func(directory string) string {
		return strings.Replace(messagesLine(message("m1", "lane")+","+message("m2", "owner")), "{", `{"workingDirectory":`+marshal(t, directory)+",", 1)
	}
	fake := newFakeDock(t)
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	evidence := func() (lane, owner any) {
		messages := h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"})["messages"].([]any)
		return messages[0].(object)["evidence"], messages[1].(object)["evidence"]
	}
	const text = `[{"type":"text","text":"report.txt"},{"type":"text","text":"all tests passed"},{"type":"text","text":"../outside.txt"}]`

	fake.answer("messages", messagesLine(message("m1", "lane")+","+message("m2", "owner"))) // An older dori-dock.
	lane, _ := evidence()
	requireJSON(t, lane, text)
	fake.answer("messages", history(project))
	lane, owner := evidence()
	blob, _ := storeFile(report)
	requireJSON(t, lane, marshal(t, []object{{"type": "file", "blob": blob}, {"type": "text", "text": "all tests passed"}, {"type": "text", "text": "../outside.txt"}}))
	requireJSON(t, owner, text)
	if paths := h.importedPaths(); !slices.Equal(paths, []string{report}) {
		t.Errorf("imported %q", paths)
	}
}
