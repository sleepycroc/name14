package adapterhost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvidenceAndSegmentsKeepIndependentPositions(t *testing.T) {
	f := setup(t)
	store := f.cfg.Store
	file, err := store.Put(strings.NewReader("segment"), "note.txt", "text/plain")
	check(t, err)
	proof, err := store.Put(strings.NewReader("evidence"), "proof.pdf", "application/pdf")
	check(t, err)
	get := func(evidence any) string {
		t.Helper()
		row := map[string]any{"id": "claim", "segments": []filePart{{"file", file}}, "evidence": evidence}
		data, err := json.Marshal(map[string]any{"messages": []any{row}})
		check(t, err)
		path := filepath.Join(f.cfg.Home, "incoming")
		check(t, os.WriteFile(path+".tmp", data, 0600))
		check(t, os.Rename(path+".tmp", path))
		return f.call(t.Context(), `{"method":"threads.get","params":{"space":"t","thread":"history"}}`, 200)
	}
	link := map[string]string{"type": "url", "url": "https://example.org/report"}
	get([]any{filePart{"file", proof}, link})
	raw := get([]any{map[string]string{"type": "text", "text": "proof.pdf"}, link})
	var got struct {
		Messages []struct {
			Segments []filePart
			Evidence []struct {
				filePart
				URL string
			}
		}
	}
	check(t, json.Unmarshal([]byte(raw), &got))
	m := got.Messages[0]
	if len(m.Segments) != 1 || m.Segments[0].Blob != file || len(m.Evidence) != 2 || m.Evidence[0].Type != "file" || m.Evidence[0].Blob != proof || m.Evidence[1].URL != link["url"] {
		t.Fatal(raw)
	}
}
