package adapterhost

import (
	"encoding/json"

	"golang.org/x/text/unicode/norm"

	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type messageRef struct {
	threadRef
	id string
}

// Keep the existing nonnegative segment positions. Evidence index i uses
// -(i+1) so URLs and text count toward the index without occupying a row.
func (a *adapter) restoreEvidence(ref messageRef, m object, saved []blobs.MessageFile) error {
	raw, ok := m["evidence"]
	if !ok {
		return nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	for i, entry := range entries {
		var part filePart
		if err := json.Unmarshal(entry, &part); err != nil {
			return err
		}
		position := -1 - i
		switch {
		case len(saved) > 0 && saved[len(saved)-1].Position == position:
			part = filePart{"file", saved[len(saved)-1].Blob}
			saved = saved[:len(saved)-1]
		case part.Type == "file":
			b := part.Blob
			if err := a.cfg.Store.MapMessageFile(a.ID, ref.Space, ref.Thread, ref.id, position, b.SHA256, norm.NFC.String(b.Name)); err != nil {
				return err
			}
		default:
			continue
		}
		part.Blob.Name = norm.NFC.String(part.Blob.Name)
		data, err := json.Marshal(part)
		if err != nil {
			return err
		}
		entries[i] = data
	}
	if len(entries) == 0 {
		return nil
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	m["evidence"] = data
	return nil
}
