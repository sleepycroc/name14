package chat_test

import (
	"testing"

	"github.com/sleepycroc/name14/adapters/dori-dock/internal/chat"
)

func TestTitlesShowOnlyTheNameOfMacPaths(t *testing.T) {
	for text, want := range map[string]string{
		"/Users/me/a.txt":                              "a.txt",
		"see /Users/me/a.txt.":                         "see a.txt.",
		"/Users/me/a.txt를 봐줘":                          "a.txt를 봐줘",
		"파일:/tmp/x/로그.log, /private/var/y.log":         "파일:로그.log, y.log",
		"(/Users/me/a.txt)":                            "(a.txt)",
		"/Users/me/app/(tabs)/page.tsx:12":             "page.tsx:12",
		"/Users/me/copy(1)":                            "copy(1)",
		"/Users/me/dir/":                               "dir",
		"~/notes/todo.md":                              "todo.md",
		"/users/me/lower.txt":                          "lower.txt",
		`open "/Users/me/My Files/a b.txt" now`:        `open "a b.txt" now`,
		"`/Users/me/My Files/a b.txt`":                 "`a b.txt`",
		`/Users/me/My\ Files/a.txt`:                    "a.txt",
		"`/usr/bin/diff /Users/me/a /Users/me/b`":      "`diff a b`",
		"[log](/Users/me/a.log)":                       "[log](a.log)",
		"file:///Users/me/My%20Files/a%20b.txt done":   "a b.txt done",
		"vscode://file/Users/me/a.go:3":                "a.go:3",
		"https://example.com/Users/me/a.txt":           "https://example.com/Users/me/a.txt",
		"POST /v1/pair and/or ./etc/x, src/bin/y, 1/2": "POST /v1/pair and/or ./etc/x, src/bin/y, 1/2",
	} {
		t.Run(text, func(t *testing.T) {
			result, err := chat.Public(chat.Thread{Title: &text, DisplayTitle: text})
			if err != nil {
				t.Fatal(err)
			}
			got := result.(map[string]any)
			if got["displayTitle"] != want || got["title"] != want {
				t.Errorf("got %q and %q, want %q", got["displayTitle"], got["title"], want)
			}
		})
	}
}
