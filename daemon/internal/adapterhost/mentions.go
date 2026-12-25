package adapterhost

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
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
	// written marks the place in a text where the outbox name of the file at position was.
	written bool
}

func (s segment) isFile() bool { return s.Type == "file" || s.Type == "missing_file" }

// align gives every file of a message exactly one segment, whatever dori-dock still reports of it.
//
// dori-dock reports some files that are gone from the Mac only as the text that was their path. Such a file
// comes back from saved, which is ordered by position: in place of its outbox name if the text has one, else
// before the next reported file. Outbox names are the only text that is ever removed, and saved has a file for
// each of them.
func align(parts []json.RawMessage, saved []blobs.MessageFile, outbox outboxNames) ([]segment, error) {
	var segments, reported []segment
	place := map[int]int{} // the last segment with the outbox name of a position
	for _, raw := range parts {
		var s segment
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		s.raw = raw
		if s.isFile() {
			reported = append(reported, s)
		}
		split, err := outbox.cut(s)
		if err != nil {
			return nil, err
		}
		for _, s := range split {
			if s.written {
				place[s.position] = len(segments)
			}
			segments = append(segments, s)
		}
	}

	positions := assign(reported, saved, place)
	vanished := slices.DeleteFunc(slices.Clone(saved), func(file blobs.MessageFile) bool {
		return slices.Contains(positions, file.Position)
	})
	aligned := make([]segment, 0, len(segments)+len(vanished))
	// recoverBefore adds the vanished files before a position that have no place in the text.
	recoverBefore := func(position int) {
		for len(vanished) > 0 && vanished[0].Position < position {
			if _, ok := place[vanished[0].Position]; !ok {
				aligned = append(aligned, segment{Type: "file", position: vanished[0].Position})
			}
			vanished = vanished[1:]
		}
	}
	files := 0
	for i, s := range segments {
		switch {
		case s.written:
			if place[s.position] == i && !slices.Contains(positions, s.position) {
				aligned = append(aligned, segment{Type: "file", position: s.position})
			}
		case s.isFile():
			s.position = positions[files]
			files++
			recoverBefore(s.position)
			aligned = append(aligned, s)
		default:
			aligned = append(aligned, s)
		}
	}
	recoverBefore(math.MaxInt)
	return aligned, nil
}

// assign returns the position of every reported file. Both lists are in message order, so positions only
// increase; among those assignments, the one whose files agree best with the saved ones is chosen, and the
// earliest positions among equals.
func assign(reported []segment, saved []blobs.MessageFile, place map[int]int) []int {
	total := len(reported)
	if len(saved) > 0 {
		total = max(total, saved[len(saved)-1].Position+1)
	}
	stored := make(map[int]blobs.MessageFile, len(saved))
	for _, file := range saved {
		stored[file.Position] = file
	}
	agreement := func(s segment, position int) int {
		file, ok := stored[position]
		if !ok {
			return 2 // More likely a file that was never stored than one that disagrees with the store.
		}
		score := 0
		if s.Type == "file" && s.Blob.SHA256 == file.Blob.SHA256 {
			score += 8
		}
		if named(s, file) {
			score += 4
		}
		if _, ok := place[position]; !ok {
			score++ // The text has no name that stands for this file.
		}
		return score
	}
	// best[i][p] is the agreement of the files from i on when they get positions from p on, or negative if
	// they do not fit.
	best := make([][]int, len(reported)+1)
	best[len(reported)] = make([]int, total+1)
	for i := len(reported) - 1; i >= 0; i-- {
		best[i] = make([]int, total+1)
		best[i][total] = math.MinInt32
		for p := total - 1; p >= 0; p-- {
			best[i][p] = max(best[i][p+1], agreement(reported[i], p)+best[i+1][p+1])
		}
	}
	positions := make([]int, len(reported))
	next := 0
	for i, s := range reported {
		for best[i][next] != agreement(s, next)+best[i+1][next+1] {
			next++
		}
		positions[i] = next
		next++
	}
	return positions
}

// named reports whether a reported file has the name of a saved one, or that of its outbox copy.
func named(s segment, file blobs.MessageFile) bool {
	name := s.Blob.Name
	if s.Type == "missing_file" {
		name = s.Name
	}
	name = norm.NFC.String(name)
	return name == file.Blob.Name || name == outboxName(file.Position, file.Blob.Name)
}

func outboxName(position int, name string) string { return fmt.Sprintf("%d-%s", position, name) }

// outboxNames finds the names and paths of the outbox copies a message was sent with. The zero value, and one
// for a message that no phone sent, finds none.
type outboxNames struct {
	pattern   *regexp.Regexp
	positions map[string]int
}

func newOutboxNames(outbox string, sent []blobs.OutboxFile) outboxNames {
	if len(sent) == 0 {
		return outboxNames{}
	}
	names := outboxNames{positions: make(map[string]int, len(sent))}
	var patterns []string
	for _, file := range sent {
		name := norm.NFC.String(outboxName(file.Position, file.Name))
		names.positions[name] = file.Position
		dir := regexp.QuoteMeta(filepath.Join(outbox, file.Key) + string(filepath.Separator))
		// File systems may decompose the name.
		patterns = append(patterns, "(?:"+dir+")?(?:"+regexp.QuoteMeta(name)+"|"+regexp.QuoteMeta(norm.NFD.String(name))+")")
	}
	names.pattern = regexp.MustCompile(strings.Join(patterns, "|"))
	return names
}

// cut replaces the outbox names in a text with written segments, and keeps every other byte of it.
func (n outboxNames) cut(s segment) ([]segment, error) {
	if n.pattern == nil || s.Type != "text" {
		return []segment{s}, nil
	}
	var split []segment
	kept := 0
	keep := func(end int) error {
		if kept == end {
			return nil
		}
		text := s.Text[kept:end]
		raw, err := json.Marshal(map[string]string{"type": "text", "text": text})
		split = append(split, segment{Type: "text", Text: text, raw: raw})
		return err
	}
	for from := 0; from < len(s.Text); {
		found := n.pattern.FindStringIndex(s.Text[from:])
		if found == nil {
			break
		}
		start, end := from+found[0], from+found[1]
		if !isToken(s.Text[:start], s.Text[end:]) {
			from = start + 1 // Every match starts with an ASCII character.
			continue
		}
		if err := keep(start); err != nil {
			return nil, err
		}
		name := norm.NFC.String(filepath.Base(s.Text[start:end]))
		split = append(split, segment{written: true, position: n.positions[name]})
		kept, from = end, end
	}
	if kept == 0 {
		return []segment{s}, nil
	}
	return split, keep(len(s.Text))
}

// isToken reports whether what stands between before and after is not part of a longer name or path.
func isToken(before, after string) bool {
	joins := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || strings.ContainsRune(`_-/\`, r)
	}
	last, _ := utf8.DecodeLastRuneInString(before)
	first, size := utf8.DecodeRuneInString(after)
	if first == '.' { // It ends a sentence, unless an extension follows.
		first, _ = utf8.DecodeRuneInString(after[size:])
	}
	return last != '.' && !joins(last) && !joins(first)
}
