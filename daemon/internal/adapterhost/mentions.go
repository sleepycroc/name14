package adapterhost

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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

	raw json.RawMessage
	// position is the file's place among the files of its message.
	position int
}

func (s segment) isFile() bool { return s.Type == "file" || s.Type == "missing_file" }

func newSegment(kind, key, value string) (segment, error) {
	raw, err := json.Marshal(map[string]string{"type": kind, key: value})
	return segment{Type: kind, Text: value, raw: raw}, err
}

// align gives every file of a message one segment, in the order of their positions.
//
// dori-dock reports most files that are gone from the Mac as missing, but some only as the text that was
// their path. Such a file gets a missing_file segment in place of that text, or, when the text is not
// certain to be one, beside the segments around it. saved is ordered by position.
func align(parts []json.RawMessage, saved []blobs.MessageFile, owner bool) ([]segment, error) {
	segments := make([]segment, len(parts))
	files := 0
	for i, raw := range parts {
		if err := json.Unmarshal(raw, &segments[i]); err != nil {
			return nil, err
		}
		segments[i].raw = raw
		if segments[i].isFile() {
			files++
		}
	}
	total := files
	if len(saved) > 0 {
		total = max(total, saved[len(saved)-1].Position+1)
	}
	vanished := total - files
	next := 0
	for position := range total {
		reported := slices.IndexFunc(segments[next:], segment.isFile)
		end := len(segments)
		if reported >= 0 {
			end = next + reported
		}
		for len(saved) > 0 && saved[0].Position < position {
			saved = saved[1:]
		}
		if reported >= 0 && (vanished == 0 || !isVanished(position, saved, segments[next:end], segments[end])) {
			segments[end].position = position
			next = end + 1
			continue
		}
		vanished--
		if len(saved) == 0 || saved[0].Position != position {
			continue // Neither dori-dock nor the store knows this file any more.
		}
		file, err := newSegment("missing_file", "name", saved[0].Blob.Name)
		if err != nil {
			return nil, err
		}
		file.position = position
		// The files up to the next reported one are all gone, so their names stand in this text.
		same := 0
		for _, other := range saved {
			if reported >= 0 && names(other, segments[end]) {
				break
			}
			if other.Blob.Name == saved[0].Blob.Name {
				same++
			}
		}
		found, ok := findMention(segments[next:end], saved[0], same, owner)
		if !ok {
			segments = slices.Insert(segments, end, file)
			next = end + 1
			continue
		}
		at := next + found.segment
		split := []segment{file}
		next = at + 1
		if found.before != "" {
			before, err := newSegment("text", "text", found.before)
			if err != nil {
				return nil, err
			}
			split = slices.Insert(split, 0, before)
			next++
		}
		if found.after != "" {
			after, err := newSegment("text", "text", found.after)
			if err != nil {
				return nil, err
			}
			split = append(split, after)
		}
		segments = slices.Replace(segments, at, at+1, split...)
	}
	return segments, nil
}

// isVanished reports whether the file at position is not the reported one, which follows between.
// saved starts at that position, or after it if the file was never stored.
func isVanished(position int, saved []blobs.MessageFile, between []segment, reported segment) bool {
	if len(saved) > 0 && saved[0].Position == position {
		if _, ok := findOutboxName(between, saved[0]); ok {
			return true
		}
	}
	// Equal files and equal names occur, so the strongest match decides, and the earliest among those.
	content := func(file blobs.MessageFile) bool {
		return reported.Type == "file" && file.Blob.SHA256 == reported.Blob.SHA256
	}
	named := func(file blobs.MessageFile) bool { return names(file, reported) }
	both := func(file blobs.MessageFile) bool { return content(file) && named(file) }
	for _, matches := range []func(blobs.MessageFile) bool{both, content, named} {
		if i := slices.IndexFunc(saved, matches); i >= 0 {
			return saved[i].Position != position
		}
	}
	return false
}

// names reports whether a file segment has the name of a saved file, or that of its outbox copy.
func names(file blobs.MessageFile, reported segment) bool {
	name := norm.NFC.String(reported.Blob.Name)
	if reported.Type == "missing_file" {
		name = norm.NFC.String(reported.Name)
	}
	return name == file.Blob.Name || name == outboxName(file.Position, file.Blob.Name)
}

type mention struct {
	segment       int
	before, after string
	wholeLine     bool
}

// findMention finds the text that was the path of a vanished file. same is how many vanished files from
// this one on share its name; they are the last ones to mention it, because attachments follow the text.
//
// The owner's own words can be the name of a file. Only an outbox name, or a line that is nothing but the
// name, is certain to have been a path there.
func findMention(segments []segment, file blobs.MessageFile, same int, owner bool) (mention, bool) {
	if found, ok := findOutboxName(segments, file); ok {
		return found, true
	}
	found := mentions(segments, file.Blob.Name)
	lines := slices.DeleteFunc(slices.Clone(found), func(m mention) bool { return !m.wholeLine })
	if owner || len(lines) > 0 {
		found = lines
	}
	if len(found) == 0 {
		return mention{}, false
	}
	return found[max(0, len(found)-same)], true
}

func findOutboxName(segments []segment, file blobs.MessageFile) (mention, bool) {
	found := mentions(segments, outboxName(file.Position, file.Blob.Name))
	if len(found) == 0 {
		return mention{}, false
	}
	return found[len(found)-1], true
}

// mentions returns where text segments contain name as a word of its own.
func mentions(segments []segment, name string) (found []mention) {
	name = norm.NFC.String(name)
	for i, s := range segments {
		text := norm.NFC.String(s.Text)
		for from := 0; ; {
			at := strings.Index(text[from:], name)
			if at < 0 {
				break
			}
			before, after := text[:from+at], text[from+at+len(name):]
			from += at + len(name)
			if continues(before, after) {
				continue
			}
			lineBefore := strings.TrimRight(before, " \t")
			lineAfter := strings.TrimLeft(after, " \t")
			found = append(found, mention{i, before, after,
				(lineBefore == "" || strings.HasSuffix(lineBefore, "\n")) && (lineAfter == "" || lineAfter[0] == '\n')})
		}
	}
	return found
}

// continues reports whether a name between before and after is part of a longer name or path.
func continues(before, after string) bool {
	last, _ := utf8.DecodeLastRuneInString(before)
	if before != "" && (unicode.IsLetter(last) || unicode.IsNumber(last) || strings.ContainsRune("_./-", last)) {
		return true
	}
	// Korean particles follow a name directly, so only ASCII continues it.
	word := func(c byte) bool { return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
	return after != "" && (word(after[0]) || after[0] == '_' || after[0] == '-') ||
		len(after) > 1 && after[0] == '.' && word(after[1])
}

func outboxName(position int, name string) string { return fmt.Sprintf("%d-%s", position, name) }
