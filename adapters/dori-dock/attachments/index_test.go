package attachments

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfinedRequiresCanonicalPathAndLocalDestination(t *testing.T) {
	dir := t.TempDir()
	copyPath := filepath.Join(dir, "copy")
	if err := os.WriteFile(copyPath, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if !Confined(dir, copyPath) {
		t.Fatal("regular copy refused")
	}
	outside := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(outside, []byte("unshared"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{outside, link, dir + "/folder/../copy", dir + "-other/copy"} {
		if within(dir, candidate) && candidate != link {
			t.Errorf("accepted spelling %q", candidate)
		}
		if Confined(dir, candidate) {
			t.Errorf("accepted destination %q", candidate)
		}
	}
}
