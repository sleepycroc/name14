package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type sendFields struct {
	Space  string  `json:"space"`
	Thread *string `json:"thread,omitempty"`
	Text   *string `json:"text"`
	Source string  `json:"source"`
	Key    string  `json:"idempotencyKey"`
}
type phoneSend struct {
	sendFields
	Attachments []string `json:"attachments"`
	// Names holds each attachment's name in this message. Without it, attachments get their stored names.
	Names []string `json:"attachmentNames"`
}
type adapterSend struct {
	sendFields
	Paths []string `json:"attachmentPaths"`
}

var (
	uuid   = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// canonicalID returns the lowercase form of a UUID, because clients and tools may spell the same one in either
// case. Any other id is opaque and stays as it is.
func canonicalID(id string) string {
	if uuid.MatchString(id) {
		return strings.ToLower(id)
	}
	return id
}

func (p phoneSend) valid() bool {
	if p.Space == "" || p.Thread != nil && *p.Thread == "" || p.Text == nil || p.Attachments == nil || !uuid.MatchString(p.Key) {
		return false
	}
	if p.Source != "text" && p.Source != "voice" || strings.TrimSpace(*p.Text) == "" && len(p.Attachments) == 0 {
		return false
	}
	for _, sha := range p.Attachments {
		if !digest.MatchString(sha) {
			return false
		}
	}
	if p.Names == nil {
		return true
	}
	return len(p.Names) == len(p.Attachments) &&
		!slices.ContainsFunc(p.Names, func(name string) bool { return !blobs.ValidName(name) })
}

func (a *adapter) send(ctx context.Context, p phoneSend) (json.RawMessage, error) {
	dir := filepath.Join(a.cfg.Home, "outbox", p.Key)
	out := adapterSend{p.sendFields, make([]string, len(p.Attachments))}
	files := make([]blobs.OutboxFile, len(p.Attachments))
	for i, sha := range p.Attachments {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := ""
		if p.Names != nil {
			name = p.Names[i]
		}
		file, path, err := a.materialize(dir, i, sha, name)
		if err != nil {
			return nil, err
		}
		files[i], out.Paths[i] = blobs.OutboxFile{Key: p.Key, Position: i, SHA256: sha, Name: file.Name}, path
	}
	// Recorded before the send, because a refresh can see the message before the send returns.
	if err := a.cfg.Store.RecordOutbox(a.ID, p.Space, p.Key, files); err != nil {
		return nil, err
	}
	raw, err := a.call(ctx, "threads.send", out)
	if err != nil {
		return nil, err
	}
	var sent struct{ ThreadID, MessageID string }
	if json.Unmarshal(raw, &sent) != nil || sent.ThreadID == "" || sent.MessageID == "" {
		return nil, errors.New("invalid send receipt")
	}
	if err := a.cfg.Store.BindOutbox(a.ID, p.Space, p.Key, sent.ThreadID, canonicalID(sent.MessageID)); err != nil {
		return nil, err
	}
	for _, file := range files {
		if err := a.cfg.Store.MapSentFile(a.ID, p.Space, sent.ThreadID, sent.MessageID, file.Position, file.SHA256, file.Name); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// Publish a complete copy atomically: concurrent retries must never read a
// partial file, and changes in the outbox must not mutate the durable blob.
// Without a name, the copy gets the stored one.
func (a *adapter) materialize(dir string, i int, sha, name string) (blobs.Blob, string, error) {
	b, src, err := a.cfg.Store.Get(sha)
	if err != nil {
		return b, "", err
	}
	defer src.Close()
	if name == "" {
		name = blobs.CleanName(b.Name)
	}
	b.Name = norm.NFC.String(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return b, "", err
	}
	dst, err := os.CreateTemp(dir, ".copy-*")
	if err != nil {
		return b, "", err
	}
	path := filepath.Join(dir, outboxName(i, b.Name))
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err == nil {
		err = os.Rename(dst.Name(), path)
	}
	if err != nil {
		return b, "", errors.Join(err, os.Remove(dst.Name()))
	}
	return b, path, nil
}

type object map[string]json.RawMessage

func (a *adapter) get(ctx context.Context, p getParams) (json.RawMessage, error) {
	raw, err := a.call(ctx, "threads.get", p)
	if err != nil {
		return nil, err
	}
	var result object
	var messages []object
	if json.Unmarshal(raw, &result) != nil || json.Unmarshal(result["messages"], &messages) != nil || messages == nil {
		return nil, errors.New("invalid thread history")
	}
	for _, m := range messages {
		if err := a.restore(p.threadRef, m); err != nil {
			return nil, err
		}
	}
	result["messages"], err = json.Marshal(messages)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

type filePart struct {
	Type string     `json:"type"`
	Blob blobs.Blob `json:"blob"`
}

func (a *adapter) restore(ref threadRef, m object) error {
	var id string
	var parts []json.RawMessage
	if json.Unmarshal(m["id"], &id) != nil || id == "" || json.Unmarshal(m["segments"], &parts) != nil || parts == nil {
		return errors.New("invalid message")
	}
	sent, err := a.cfg.Store.OutboxFiles(a.ID, ref.Space, ref.Thread, canonicalID(id))
	if err != nil {
		return err
	}
	saved, err := a.savedFiles(messageRef{ref, id}, sent)
	if err != nil {
		return err
	}
	// MessageFiles is ordered by position. Negative positions are evidence
	// indexes; they must never be appended to the segment list.
	n := 0
	for n < len(saved) && saved[n].Position < 0 {
		n++
	}
	if err := a.restoreEvidence(messageRef{ref, id}, m, saved[:n]); err != nil {
		return err
	}
	saved = saved[n:]
	segments, err := align(parts, saved, newOutboxNames(filepath.Join(a.cfg.Home, "outbox"), sent))
	if err != nil {
		return err
	}
	stored := make(map[int]blobs.Blob, len(saved))
	for _, file := range saved {
		stored[file.Position] = file.Blob
	}
	parts = parts[:0]
	for _, s := range segments {
		blob, ok := stored[s.position]
		switch {
		case !s.isFile() || !ok && s.Type == "missing_file":
			parts = append(parts, s.raw)
			continue
		case !ok:
			var part filePart
			if err := json.Unmarshal(s.raw, &part); err != nil {
				return err
			}
			blob = part.Blob
			if err := a.cfg.Store.MapMessageFile(a.ID, ref.Space, ref.Thread, id, s.position, blob.SHA256, norm.NFC.String(blob.Name)); err != nil {
				return err
			}
		}
		blob.Name = norm.NFC.String(blob.Name)
		encoded, err := json.Marshal(filePart{"file", blob})
		if err != nil {
			return err
		}
		parts = append(parts, encoded)
	}
	data, err := json.Marshal(parts)
	if err == nil {
		m["segments"] = data
	}
	return err
}

// savedFiles returns the stored files of a message, which include all files it was sent with, even while the
// send has not returned.
func (a *adapter) savedFiles(ref messageRef, sent []blobs.OutboxFile) ([]blobs.MessageFile, error) {
	saved, err := a.cfg.Store.MessageFiles(a.ID, ref.Space, ref.Thread, ref.id)
	if err != nil {
		return nil, err
	}
	complete := true
	for _, file := range sent {
		if slices.ContainsFunc(saved, func(s blobs.MessageFile) bool { return s.Position == file.Position }) {
			continue
		}
		complete = false
		if err := a.cfg.Store.MapMessageFile(a.ID, ref.Space, ref.Thread, ref.id, file.Position, file.SHA256, file.Name); err != nil {
			return nil, err
		}
	}
	if complete {
		return saved, nil
	}
	return a.cfg.Store.MessageFiles(a.ID, ref.Space, ref.Thread, ref.id)
}
