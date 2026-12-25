package main

import (
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func binDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("binary "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// plistValues reads the flat dictionary of a launchd plist: strings, booleans and string arrays.
func plistValues(t *testing.T, path string) map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	values := map[string]any{}
	decoder := xml.NewDecoder(file)
	var key string
	var inArray bool
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return values
		}
		if err != nil {
			t.Fatal(err)
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "array" {
			inArray = false
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key", "string":
			var text string
			if err := decoder.DecodeElement(&text, &start); err != nil {
				t.Fatal(err)
			}
			switch {
			case start.Name.Local == "key":
				key = text
			case inArray:
				list, _ := values[key].([]string)
				values[key] = append(list, text)
			default:
				values[key] = text
			}
		case "array":
			inArray = true
		case "true", "false":
			values[key] = start.Name.Local == "true"
		}
	}
}

func TestInstallAndUninstall(t *testing.T) {
	source := binDir(t, "name14d", "name14", "name14-adapter-dori-dock")
	// Characters that must be escaped in XML, and the space of "Application Support".
	home := filepath.Join(t.TempDir(), "a & <b> home")
	agents := filepath.Join(t.TempDir(), "agents")

	err := run([]string{"install", "--bin-dir", source, "--home", home, "--launchagents-dir", agents, "--no-bootstrap"})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range binaries {
		path := filepath.Join(home, "bin", name)
		content, err := os.ReadFile(path)
		if err != nil || string(content) != "binary "+name {
			t.Fatalf("%s: content %q, error %v", name, content, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("%s: info %v, error %v", name, info, err)
		}
	}

	plist := filepath.Join(agents, "com.sleepycroc.name14.plist")
	info, err := os.Stat(plist)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("plist: info %v, error %v", info, err)
	}
	if plutil, err := exec.LookPath("plutil"); err == nil { // macOS only
		if out, err := exec.Command(plutil, "-lint", plist).CombinedOutput(); err != nil {
			t.Fatalf("plutil: %v: %s", err, out)
		}
	}
	want := map[string]any{
		"Label":             "com.sleepycroc.name14",
		"ProgramArguments":  []string{filepath.Join(home, "bin", "name14d"), "--home", home},
		"RunAtLoad":         true,
		"KeepAlive":         true,
		"StandardOutPath":   filepath.Join(home, "logs", "name14d.out.log"),
		"StandardErrorPath": filepath.Join(home, "logs", "name14d.err.log"),
	}
	if got := plistValues(t, plist); !reflect.DeepEqual(got, want) {
		t.Fatalf("plist = %#v, want %#v", got, want)
	}
	if info, err := os.Stat(filepath.Join(home, "logs")); err != nil || !info.IsDir() {
		t.Fatalf("logs directory: %v", err)
	}

	if err := run([]string{"uninstall", "--launchagents-dir", agents, "--no-bootstrap"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plist); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("plist still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "bin", "name14d")); err != nil {
		t.Fatalf("uninstall must keep data: %v", err)
	}
}

func TestInstallWithoutDaemonFails(t *testing.T) {
	source := binDir(t, "name14")
	home, agents := filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "agents")

	err := run([]string{"install", "--bin-dir", source, "--home", home, "--launchagents-dir", agents, "--no-bootstrap"})

	if err == nil || !strings.Contains(err.Error(), "name14d not found") {
		t.Fatalf("error = %v", err)
	}
	for _, path := range []string{home, agents} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s was created: %v", path, err)
		}
	}
}

// A fake launchctl stands in on PATH, so no real LaunchAgent is ever touched.
func TestLaunchctlCalls(t *testing.T) {
	fake := t.TempDir()
	calls, loaded := filepath.Join(fake, "calls"), filepath.Join(fake, "loaded")
	script := `#!/bin/sh
echo "$@" >> "` + calls + `"
case "$1" in
print) [ -f "` + loaded + `" ] || exit 113 ;;
bootstrap) : > "` + loaded + `" ;;
esac
`
	if err := os.WriteFile(filepath.Join(fake, "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake)
	source, home, agents := binDir(t, "name14d"), t.TempDir(), t.TempDir()
	install := []string{"install", "--bin-dir", source, "--home", home, "--launchagents-dir", agents}

	for _, args := range [][]string{install, install, {"uninstall", "--launchagents-dir", agents}} {
		if err := run(args); err != nil {
			t.Fatal(err)
		}
	}

	domain := "gui/" + strconv.Itoa(os.Getuid())
	service := domain + "/com.sleepycroc.name14"
	bootstrap := "bootstrap " + domain + " " + filepath.Join(agents, "com.sleepycroc.name14.plist")
	want := strings.Join([]string{
		"print " + service, bootstrap, // first install
		"print " + service, "bootout " + service, bootstrap, // reinstall
		"print " + service, "bootout " + service, // uninstall
	}, "\n") + "\n"
	got, err := os.ReadFile(calls)
	if err != nil || string(got) != want {
		t.Fatalf("calls = %q (%v), want %q", got, err, want)
	}
}
