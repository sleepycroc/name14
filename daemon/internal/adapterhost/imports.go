package adapterhost

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"sync"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
	"github.com/sleepycroc/name14/daemon/internal/blobs"
)

type importParams struct {
	Path   string `json:"path"`
	CallID string `json:"callId"`
	threadRef
}

var errDenied = errors.New("file not authorized by thread history")

// The active request, not the adapter's path or a phone-supplied role,
// determines which history can grant access. Read it lazily once per get.
type importScope struct {
	ctx    context.Context
	grants func() (grants, error)
}

func (m Manifest) scope(ctx context.Context, p getParams) *importScope {
	return &importScope{ctx: ctx, grants: sync.OnceValues(func() (grants, error) {
		reported, err := m.reported(ctx, p)
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "adapter.history", "app", m.ID, "error", err)
		}
		return reported, err
	})}
}

func (c *connection) importAllowed(ctx context.Context, store *blobs.Store, p importParams) (blobs.Blob, error) {
	if !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path {
		return blobs.Blob{}, errDenied
	}
	var scope *importScope
	switch {
	case p.CallID != "" && p.Space == "" && p.Thread == "":
		c.mu.Lock()
		scope = c.pending[p.CallID].access
		c.mu.Unlock()
	case p.CallID == "" && p.Space != "" && p.Thread != "":
		// Watches do not have a parent RPC. Verify each independently.
		scope = c.manifest.scope(ctx, getParams{threadRef: p.threadRef})
	default:
		return blobs.Blob{}, errDenied
	}
	if scope == nil || scope.ctx.Err() != nil {
		return blobs.Blob{}, errDenied
	}
	shared, err := scope.grants()
	if err != nil || scope.ctx.Err() != nil || ctx.Err() != nil {
		return blobs.Blob{}, errDenied
	}
	granted, ok := shared.files[p.Path]
	if !ok {
		return blobs.Blob{}, errDenied
	}
	attachment, err := history.Inside(shared.dir, p.Path)
	switch {
	case err != nil || attachment != granted.managed:
		return blobs.Blob{}, errDenied
	case attachment:
		return importAttachment(store, shared.dir, p.Path)
	case granted.root != "":
		return importConfined(store, granted.root, p.Path)
	}
	return store.ImportPath(p.Path)
}

func importAttachment(store *blobs.Store, dir, path string) (blobs.Blob, error) {
	// Reject redirects at the profile and attachments directories.
	for _, part := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(part)
		if err != nil || !info.IsDir() {
			return blobs.Blob{}, errDenied
		}
	}
	return importConfined(store, dir, path)
}

// importConfined imports a file that must not lead out of dir. It opens the file through a root handle, so the
// check before is not relied on for confinement during the actual read.
func importConfined(store *blobs.Store, dir, path string) (blobs.Blob, error) {
	if inside, err := history.Inside(dir, path); err != nil || !inside {
		return blobs.Blob{}, errDenied
	}
	directory, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return blobs.Blob{}, err
	}
	file, err := filepath.EvalSymlinks(path)
	if err != nil {
		return blobs.Blob{}, err
	}
	rel, err := filepath.Rel(directory, file)
	if err != nil {
		return blobs.Blob{}, err
	}
	root, err := os.OpenRoot(directory) // It refuses a rel that leads out.
	if err != nil {
		return blobs.Blob{}, err
	}
	defer root.Close()
	if info, err := root.Stat(rel); err != nil || !info.Mode().IsRegular() {
		return blobs.Blob{}, errDenied
	}
	opened, err := root.Open(rel)
	if err != nil {
		return blobs.Blob{}, err
	}
	defer opened.Close()
	return store.Put(opened, blobs.CleanName(filepath.Base(path)), mime.TypeByExtension(filepath.Ext(path)))
}
