package chat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/dock"
	"github.com/sleepycroc/name14/adapters/dori-dock/internal/stdio"
)

// Importer copies the file at an absolute path into the daemon's blob store.
// A refusal by the daemon is an *stdio.Error.
type Importer func(ctx context.Context, path string) (Blob, error)

// Mapper converts dori-dock's messages. It imports each file of a message once and remembers the blob,
// so a file that is edited later still shows what the message referred to.
type Mapper struct {
	importFile Importer
	log        *slog.Logger

	mu       sync.Mutex
	imported map[fileKey]Blob
}

type fileKey struct{ space, message, path string }

func NewMapper(importFile Importer, log *slog.Logger) *Mapper {
	return &Mapper{importFile: importFile, log: log, imported: map[fileKey]Blob{}}
}

// Messages converts the messages of a page, importing the files they refer to.
func (m *Mapper) Messages(ctx context.Context, space string, page dock.History) ([]Message, error) {
	share := history.SegmentPolicy()
	out := make([]Message, 0, len(page.Messages))
	for _, message := range page.Messages {
		local := message.Role == "dori" || message.Role == "lane"
		mapped := Message{
			ID: message.ID, Role: message.Role, Source: message.Source,
			CreatedAt: message.CreatedAt, LaneKey: message.LaneKey,
			Segments: make([]Part, 0, len(message.Segments)),
			Evidence: make([]Part, 0, len(message.Evidence)),
		}
		for _, segment := range message.Segments {
			if segment.Type == dock.FileSegment && !share(message.Role, segment.Path, segment.Managed) {
				mapped.Segments = append(mapped.Segments, newText(filepath.Base(segment.Path)))
				continue
			}
			part, err := m.segment(ctx, space, message.ID, segment)
			if err != nil {
				return nil, err
			}
			mapped.Segments = append(mapped.Segments, part)
		}
		relative := make(map[int]string, len(message.EvidenceFiles))
		for _, file := range message.EvidenceFiles {
			if local && file.Index >= 0 && file.Index < len(message.Evidence) {
				relative[file.Index] = history.RelativeFile(message.Evidence[file.Index], file.Path, page.WorkingDirectory)
			}
		}
		for i, evidence := range message.Evidence {
			if !local && evidencePath(evidence) != "" {
				mapped.Evidence = append(mapped.Evidence, newText(filepath.Base(evidencePath(evidence))))
				continue
			}
			part, err := m.evidence(ctx, space, message.ID, evidence, relative[i])
			if err != nil {
				return nil, err
			}
			mapped.Evidence = append(mapped.Evidence, part)
		}
		out = append(out, mapped)
	}
	return out, nil
}

func (m *Mapper) segment(ctx context.Context, space, message string, segment dock.Segment) (Part, error) {
	switch segment.Type {
	case dock.TextSegment:
		return newText(segment.Text), nil
	case dock.FileSegment:
		missing := newMissingFile(filepath.Base(segment.Path))
		if !segment.Exists {
			return missing, nil
		}
		return m.file(ctx, fileKey{space, message, segment.Path}, missing)
	default:
		return nil, fmt.Errorf("message %s has unknown segment type %q", message, segment.Type)
	}
}

// evidence converts one entry. relative is the file it names with a relative path, or "".
func (m *Mapper) evidence(ctx context.Context, space, message, evidence, relative string) (Part, error) {
	text := newText(evidence)
	if path := cmp.Or(evidencePath(evidence), relative); path != "" {
		return m.file(ctx, fileKey{space, message, path}, text)
	}
	if isURL(evidence) {
		return newURL(evidence), nil
	}
	return text, nil
}

// file imports a file, or returns fallback when the daemon refuses it: one unreadable or oversized file
// must not make the whole thread unreadable.
func (m *Mapper) file(ctx context.Context, key fileKey, fallback Part) (Part, error) {
	m.mu.Lock()
	blob, ok := m.imported[key]
	m.mu.Unlock()
	if ok {
		return newFile(blob), nil
	}
	// Evidence has no CLI exists bit. A moved file still has a valid
	// previously imported blob; only check disk on an evidence cache miss.
	if _, evidence := fallback.(textPart); evidence {
		if info, err := os.Stat(key.path); err != nil || !info.Mode().IsRegular() {
			return fallback, nil
		}
	}
	blob, err := m.importFile(ctx, key.path)
	var refused *stdio.Error
	if errors.As(err, &refused) {
		m.log.Warn("the daemon did not import a file", "path", key.path, "err", err)
		return fallback, nil
	}
	if err != nil {
		return nil, fmt.Errorf("import %s: %w", key.path, err)
	}
	m.mu.Lock()
	m.imported[key] = blob
	m.mu.Unlock()
	return newFile(blob), nil
}

// evidencePath returns the Mac path that evidence consists of, or "" when it is something else.
func evidencePath(evidence string) string {
	if filepath.IsAbs(evidence) {
		return evidence
	}
	if parsed, err := url.Parse(evidence); err == nil && parsed.Scheme == "file" {
		return parsed.Path
	}
	return ""
}

// isURL reports whether evidence is one URL that does not contain a Mac path.
func isURL(evidence string) bool {
	parsed, err := url.Parse(evidence)
	return err == nil && parsed.Scheme != "" && parsed.Host != "" &&
		!strings.ContainsFunc(evidence, func(r rune) bool { return r <= ' ' }) && redact(evidence) == evidence
}
