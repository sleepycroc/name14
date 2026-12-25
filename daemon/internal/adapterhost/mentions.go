package adapterhost

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"

	"golang.org/x/text/unicode/norm"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type segment struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
	Blob struct {
		SHA256 string `json:"sha256"`
		Name   string `json:"name"`
	} `json:"blob"`
}

func (s segment) isFile() bool { return s.Type == "file" || s.Type == "missing_file" }

// markVanished puts a missing_file part where the text names a saved file that has no part of its own.
// dori-dock reports a file that is gone from the Mac as text, so without this the phone would show the
// name in the text and the restored file next to it.
func markVanished(parts []json.RawMessage, saved []blobs.MessageFile) ([]json.RawMessage, error) {
	if len(saved) == 0 {
		return parts, nil
	}
	segments := make([]segment, len(parts))
	for i, raw := range parts {
		if err := json.Unmarshal(raw, &segments[i]); err != nil {
			return nil, err
		}
	}
	known := map[string]bool{}
	for _, file := range saved {
		known[file.Blob.SHA256] = true
	}
	// Files keep their order, so each one is looked for after the one before it.
	next := 0
	for i, file := range saved {
		// A file sent from a phone has its outbox name on the Mac.
		names := []string{outboxName(file.Position, file.Blob.Name), file.Blob.Name}
		// Names repeat, so content decides which file a part is, unless the file changed since it was saved.
		reports := func(s segment) bool {
			named := slices.Contains(names, norm.NFC.String(s.Name+s.Blob.Name))
			return s.Type == "missing_file" && named ||
				s.Type == "file" && (s.Blob.SHA256 == file.Blob.SHA256 || named && !known[s.Blob.SHA256])
		}
		rest := segments[next:]
		reported := slices.IndexFunc(rest, reports)
		at, before, after := -1, "", ""
		// Equal files are interchangeable: with fewer parts than files, an earlier mention is one of them.
		if count(rest, reports) < count(saved[i:], func(f blobs.MessageFile) bool { return f.Blob.SHA256 == file.Blob.SHA256 }) {
			at, before, after = findMention(rest, names)
		}
		if reported >= 0 && (at < 0 || reported < at) {
			next += reported + 1
			continue
		}
		if at < 0 {
			continue
		}
		at += next
		split := []segment{{Type: "missing_file", Name: file.Blob.Name}}
		if before != "" {
			split = slices.Insert(split, 0, segment{Type: "text", Text: before})
		}
		next = at + len(split)
		if after != "" {
			split = append(split, segment{Type: "text", Text: after})
		}
		encoded := make([]json.RawMessage, len(split))
		for i, s := range split {
			value := map[string]string{"type": s.Type, "text": s.Text}
			if s.isFile() {
				value = map[string]string{"type": s.Type, "name": s.Name}
			}
			data, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			encoded[i] = data
		}
		segments = slices.Replace(segments, at, at+1, split...)
		parts = slices.Replace(parts, at, at+1, encoded...)
	}
	return parts, nil
}

func count[T any](items []T, match func(T) bool) (n int) {
	for _, item := range items {
		if match(item) {
			n++
		}
	}
	return n
}

// findMention returns the index of the text that mentions a file by one of names, most specific first,
// and the text around the mention, or -1. A line with only the name is how files are attached, so it wins
// over a mention within a sentence.
func findMention(segments []segment, names []string) (at int, before, after string) {
	for _, name := range names {
		quoted := regexp.QuoteMeta(norm.NFC.String(name))
		for _, pattern := range []string{
			`(?m)^[ \t]*(` + quoted + `)[ \t]*$`,
			`(?:^|[^\pL\pN_./-])(` + quoted + `)(?:$|[^0-9A-Za-z_.-]|\.(?:$|[^0-9A-Za-z]))`,
		} {
			mention := regexp.MustCompile(pattern)
			for i, s := range segments {
				if s.Type != "text" {
					continue
				}
				text := norm.NFC.String(s.Text)
				if loc := mention.FindStringSubmatchIndex(text); loc != nil {
					return i, text[:loc[2]], text[loc[3]:]
				}
			}
		}
	}
	return -1, "", ""
}

func outboxName(position int, name string) string { return fmt.Sprintf("%d-%s", position, name) }
