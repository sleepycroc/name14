package adapter_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/adapter"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/chat"
)

func checkStrings(t *testing.T, value any, forbidden []string) {
	t.Helper()
	switch v := value.(type) {
	case string:
		for _, path := range forbidden {
			if path != "" && strings.Contains(v, path) {
				t.Errorf("path %q survived in %q", path, v)
			}
		}
	case []any:
		for _, child := range v {
			checkStrings(t, child, forbidden)
		}
	case object:
		for _, child := range v {
			checkStrings(t, child, forbidden)
		}
	}
}

func TestPathsInProfilesEventsAndClaimIDs(t *testing.T) {
	const path = "/Users/example/Library/Application Support/Notes/report.pdf"
	fake := newFakeDock(t)
	fake.answer("profiles", strings.Replace(goldenProfiles, "업무", "Test "+path, 1))
	claim := func(dir string) string {
		return marshal(t, object{
			"id": "claim:live:" + dir + "/proof.pdf", "laneKey": "live", "role": "lane",
			"createdAt": "2026-12-25T00:00:00Z", "source": "cli",
			"segments": []object{{"type": "text", "text": "clang -I" + path + " -c main.c"}},
			"evidence": []string{"review " + path},
		})
	}
	fake.answer("messages", messagesLine(claim("/Users/example/a")+","+claim("/Users/example/b")))
	h, w := startAdapter(t, fake, adapter.DefaultTiming)
	w.emit(t, strings.ReplaceAll(doneLine, "로그인 버그 수정", "Build -I"+path))
	bad := []string{"/Users/", "Support/Notes", "Application Support"}
	checkStrings(t, receive(t, h.events, "done"), bad)
	checkStrings(t, h.result("spaces.list", object{}), bad)
	get := func() object { return h.result("threads.get", object{"space": "work", "thread": "4F0C2B9A"}) }
	first := get()
	checkStrings(t, first, bad)
	requireJSON(t, get(), marshal(t, first))
	m := first["messages"].([]any)
	if m[0].(object)["id"] == m[1].(object)["id"] {
		t.Fatal("distinct claim IDs collided")
	}
}

func realHistory(t testing.TB) ([]byte, string) {
	bin := os.Getenv("DORI_DOCK_BIN")
	if bin == "" {
		t.Skip("DORI_DOCK_BIN is not set")
	}
	home := t.TempDir()
	t.Setenv("DORI_DOCK_HOME", home)
	writeSettings(t, home)
	cli := func(args ...string) []byte {
		data, err := exec.CommandContext(t.Context(), bin, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, data)
		}
		return data
	}
	cli("reply", "--dori", "t", "--thread", "privacy", "--text", "Build: clang -I/Users/example/Work/sdk/include -c main.c")
	return cli("api", "messages", "--dori", "t", "--thread", "privacy"), home
}

// Exercise the schema-checked adapter with path-bearing free-form fields.
func TestRealMessagesPathSweep(t *testing.T) {
	raw, home := realHistory(t)
	var history object
	if err := json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	fake := newFakeDock(t)
	h, _ := startAdapter(t, fake, adapter.DefaultTiming)
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{home, userHome + "/Library/Application Support/Notes/report.pdf", "/Users/example/Library/Application Support/Notes/report.pdf", "/Applications", "/System"} {
		th := history["thread"].(object)
		msg := history["messages"].([]any)[0].(object)
		th["title"], th["displayTitle"], th["laneKey"] = path, "Build "+path, path
		msg["id"], msg["laneKey"], msg["evidence"] = "claim:qa:"+path, path, []string{"see " + path}
		fake.answer("messages", marshal(t, history))
		got := h.result("threads.get", object{"space": "t", "thread": "privacy"})
		checkStrings(t, got, []string{"/Users/", userHome, home, "Support/Notes/", path})
	}
}

// Also exercise the final privacy boundary on every string, even enum and
// timestamp fields that the CLI normally constrains.
func FuzzRealMessageStrings(f *testing.F) {
	raw, home := realHistory(f)
	user, err := os.UserHomeDir()
	if err != nil {
		f.Fatal(err)
	}
	for _, seed := range []string{"Application Support", "Work", "한 글"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, dir string) {
		if len(dir) > 100 {
			return
		}
		var history object
		if err := json.Unmarshal(raw, &history); err != nil {
			t.Fatal(err)
		}
		var inject func(any) any
		inject = func(v any) any {
			switch x := v.(type) {
			case object:
				for k, child := range x {
					x[k] = inject(child)
				}
			case []any:
				for i, child := range x {
					x[i] = inject(child)
				}
			case string:
				return x + "\n-I/Users/example/" + dir + "/proof.pdf\n" + home + "\n" + user + "/test"
			}
			return v
		}
		got, err := chat.Public(inject(history))
		if err != nil {
			t.Fatal(err)
		}
		checkStrings(t, got, []string{"/Users/", home, user})
	})
}
