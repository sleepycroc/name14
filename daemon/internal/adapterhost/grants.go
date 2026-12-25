package adapterhost

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sleepycroc/name14/adapters/dori-dock/history"
)

// grants are the files that one page of a thread shares.
type grants struct {
	dir   string // where dori-dock keeps its copies of attachments
	files map[string]grant
}

type grant struct {
	// managed marks dori-dock's own copy of an attachment. In its directory, nothing else is shared.
	managed bool
	// root is the directory the file must really be in, or "" when it may be anywhere.
	root string
}

func (g grants) add(path string, added grant) {
	if current, ok := g.files[path]; ok {
		added.managed = added.managed || current.managed
		if current.root == "" {
			added.root = ""
		}
	}
	g.files[path] = added
}

func (m Manifest) env(name string) string {
	if value, ok := m.Env[name]; ok {
		return value
	}
	return os.Getenv(name)
}

type reportedHistory struct {
	API      int
	Thread   struct{ ID string }
	Messages []struct {
		ID, Role string
		Segments []struct {
			Type, Path      string
			Exists, Managed bool
		}
		Evidence      []string
		EvidenceFiles []struct {
			Index   int
			Path    string
			Managed bool
		}
	}
	HasMore              bool
	AttachmentsDirectory string
	WorkingDirectory     string
}

func (h reportedHistory) ids() []string {
	ids := make([]string, len(h.Messages))
	for i, msg := range h.Messages {
		ids[i] = msg.ID
	}
	return ids
}

func (m Manifest) history(ctx context.Context, p getParams) (reportedHistory, error) {
	var read reportedHistory
	if m.ID != "dori-dock" {
		return read, errDenied
	}
	bin := m.env("DORI_DOCK_BIN")
	if bin == "" {
		bin = "/Applications/dori-dock.app/Contents/Resources/bin/dori-dock"
		if _, err := os.Stat(bin); errors.Is(err, os.ErrNotExist) {
			bin = "dori-dock"
		}
	}
	args := []string{"api", "messages", "--dori", p.Space, "--thread", p.Thread}
	if p.Limit != nil {
		args = append(args, "--limit", strconv.Itoa(*p.Limit))
	}
	if p.Before != nil {
		args = append(args, "--before", *p.Before)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = os.Environ()
	for k, v := range m.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	data, err := cmd.Output()
	if err != nil {
		return read, err
	}
	if json.Unmarshal(data, &read) != nil || read.API != 1 || read.Thread.ID != strings.TrimPrefix(p.Thread, "dock:") {
		return read, errDenied
	}
	if !filepath.IsAbs(read.AttachmentsDirectory) {
		return read, errors.New("dori-dock is too old: it does not report its attachments directory")
	}
	return read, nil
}

// Obtain the allow-set directly from the local CLI. A stdio peer declaring
// "role=dori" is not evidence that the local program reported a path.
func (m Manifest) reported(ctx context.Context, p getParams) (grants, error) {
	whole := sync.OnceValues(func() (reportedHistory, error) {
		all := math.MaxInt
		return m.history(ctx, getParams{threadRef: p.threadRef, Limit: &all})
	})
	if p.Before != nil && history.IsReplaced(*p.Before) {
		thread, err := whole()
		if err != nil {
			return grants{}, err
		}
		id := history.OriginalID(*p.Before, thread.ids())
		if id == "" {
			return grants{}, errDenied
		}
		p.Before = &id
	}
	page, err := m.history(ctx, p)
	if err != nil {
		return grants{}, err
	}
	// An owner mention may precede the requested page. Other messages
	// supply context only; they cannot grant access to an off-page file.
	visible := map[string]bool{}
	for _, id := range page.ids() {
		visible[id] = true
	}
	thread := page
	if page.HasMore {
		if thread, err = whole(); err != nil {
			return grants{}, err
		}
	}
	shared := grants{page.AttachmentsDirectory, map[string]grant{}}
	share := history.SegmentPolicy()
	for _, msg := range thread.Messages {
		for _, s := range msg.Segments {
			if s.Type == "file" && share(msg.Role, s.Path, s.Managed) && s.Exists && visible[msg.ID] {
				shared.add(s.Path, grant{managed: s.Managed})
			}
		}
		if !visible[msg.ID] || (msg.Role != "dori" && msg.Role != "lane") {
			continue
		}
		managed := map[string]bool{}
		for _, file := range msg.EvidenceFiles {
			managed[file.Path] = file.Managed
			if file.Index < 0 || file.Index >= len(msg.Evidence) {
				continue
			}
			if path := history.RelativeFile(msg.Evidence[file.Index], file.Path, page.WorkingDirectory); path != "" {
				shared.add(path, grant{file.Managed, page.WorkingDirectory})
			}
		}
		for _, item := range msg.Evidence {
			if filepath.IsAbs(item) {
				shared.add(item, grant{managed: managed[item]})
			} else if u, err := url.Parse(item); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") {
				shared.add(u.Path, grant{managed: managed[u.Path]})
			}
		}
	}
	return shared, nil
}
