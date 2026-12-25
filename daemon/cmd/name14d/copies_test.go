package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

// The caption names the file, and both copies have one name and content, so only positions tell them apart.
func TestRealDoriDockEqualAttachmentsSurviveMoves(t *testing.T) {
	if os.Getenv("DORI_DOCK_BIN") == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	for payload, names := range map[string]string{"legacy": "", "named": `,"attachmentNames":["report.png","report.png"]`} {
		for moved, path := range map[string]string{"first copy": "*/0-report.png", "second copy": "*/1-report.png", "directory": ""} {
			t.Run(payload+" "+moved, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				home := t.TempDir()
				dock := dockSettings(t, home)
				p := mountHistory(t, ctx, home)
				upload := httptest.NewRequestWithContext(ctx, "PUT", "/v1/blobs", strings.NewReader("pixels"))
				upload.Header.Set("Authorization", p.token)
				upload.Header.Set("Content-Type", "image/png")
				upload.Header.Set("X-Name14-Filename", "report.png")
				w := httptest.NewRecorder()
				p.s.ServeHTTP(w, upload)
				var blob blobs.Blob
				check(t, json.Unmarshal(w.Body.Bytes(), &blob))
				call := func(body string) []byte {
					t.Helper()
					w := p.request("POST", "apps/dori-dock/call", body)
					if w.Code != 200 {
						t.Fatalf("%s: %d %s", body, w.Code, w.Body)
					}
					return w.Body.Bytes()
				}
				var sent struct{ ThreadID string }
				check(t, json.Unmarshal(call(fmt.Sprintf(`{"method":"threads.send","params":{"space":"t","text":"report.png: ","source":"text","attachments":[%q,%q]%s,"idempotencyKey":"7d1f0c3e-52a4-4b8e-9c61-0a2f5e8b7d34"}}`, blob.SHA256, blob.SHA256, names)), &sent))
				file := fields{"type": "file", "blob": fields{"sha256": blob.SHA256, "size": 6.0, "name": "report.png", "mime": "image/png"}}
				text := func(s string) fields { return fields{"type": "text", "text": s} }
				want := []fields{text("report.png:\n"), file, text("\n"), file}
				verify := func(when string) {
					t.Helper()
					var got struct{ Messages []struct{ Segments []fields } }
					raw := call(fmt.Sprintf(`{"method":"threads.get","params":{"space":"t","thread":%q}}`, sent.ThreadID))
					// Decoded through any, nested objects of got and want have one type.
					expected, err := json.Marshal(fields{"messages": []fields{{"segments": want}}})
					check(t, err)
					check(t, json.Unmarshal(raw, &got))
					var wanted struct{ Messages []struct{ Segments []fields } }
					check(t, json.Unmarshal(expected, &wanted))
					if !reflect.DeepEqual(got, wanted) {
						t.Fatalf("%s: got %v, want %v", when, got, wanted)
					}
				}
				verify("before the move")
				source := filepath.Join(dock, "t", "attachments")
				if path != "" {
					copies, err := filepath.Glob(filepath.Join(source, path))
					check(t, err)
					if len(copies) != 1 {
						t.Fatalf("copies: %v", copies)
					}
					source = copies[0]
				}
				check(t, os.Rename(source, filepath.Join(t.TempDir(), "moved")))
				verify("after the move")
			})
		}
	}
}
