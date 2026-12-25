package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sleepycroc/name14/daemon/internal/registry"
)

const (
	agentLabel = "com.sleepycroc.name14"
	agentFile  = agentLabel + ".plist"

	installUsage   = "name14 install --bin-dir DIR [--home DIR] [--launchagents-dir DIR] [--no-bootstrap]"
	uninstallUsage = "name14 uninstall [--launchagents-dir DIR] [--no-bootstrap]"
)

// binaries are what install copies. Only the first, the daemon, is required.
var binaries = []string{"name14d", "name14", "name14-adapter-dori-dock"}

type agentOptions struct {
	binDir, home, agentsDir string
	noBootstrap             bool
}

func agentFlags(command string, args []string) (agentOptions, error) {
	var o agentOptions
	usage := uninstallUsage
	set := flag.NewFlagSet(command, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.StringVar(&o.agentsDir, "launchagents-dir", "", "")
	set.BoolVar(&o.noBootstrap, "no-bootstrap", false, "")
	if command == "install" {
		usage = installUsage
		set.StringVar(&o.binDir, "bin-dir", "", "")
		set.StringVar(&o.home, "home", "", "")
	}
	if err := set.Parse(args); err != nil {
		return o, fmt.Errorf("%w\nusage: %s", err, usage)
	}
	if set.NArg() != 0 || command == "install" && o.binDir == "" {
		return o, fmt.Errorf("usage: %s", usage)
	}
	if o.agentsDir == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return o, err
		}
		o.agentsDir = filepath.Join(user, "Library", "LaunchAgents")
	}
	return o, nil
}

func install(args []string) error {
	o, err := agentFlags("install", args)
	if err != nil {
		return err
	}
	if o.home == "" {
		if o.home, err = registry.Home(); err != nil {
			return err
		}
	}
	// launchd does not start the daemon in this directory, so the plist needs an absolute path.
	if o.home, err = filepath.Abs(o.home); err != nil {
		return err
	}

	var found []string
	for i, name := range binaries {
		info, err := os.Stat(filepath.Join(o.binDir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist) && i > 0:
			continue
		case errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("install: %s not found in %s; build it first with scripts/build.sh", name, o.binDir)
		case err != nil:
			return fmt.Errorf("install: %w", err)
		case !info.Mode().IsRegular():
			return fmt.Errorf("install: %s is not a regular file", filepath.Join(o.binDir, name))
		}
		found = append(found, name)
	}

	bin, logs := filepath.Join(o.home, "bin"), filepath.Join(o.home, "logs")
	for _, dir := range []string{o.home, bin, logs} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	for _, name := range found {
		source, err := os.Open(filepath.Join(o.binDir, name))
		if err != nil {
			return err
		}
		err = replaceFile(filepath.Join(bin, name), source, 0o755)
		if err := errors.Join(err, source.Close()); err != nil {
			return fmt.Errorf("install %s: %w", name, err)
		}
	}

	if err := os.MkdirAll(o.agentsDir, 0o755); err != nil {
		return err
	}
	plist := filepath.Join(o.agentsDir, agentFile)
	if err := replaceFile(plist, bytes.NewReader(agentPlist(o.home)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", plist, err)
	}
	fmt.Printf("installed %s in %s\nwrote %s\n", strings.Join(found, ", "), bin, plist)

	if o.noBootstrap {
		return nil
	}
	// A loaded agent keeps its old binary and plist until it is booted out.
	if err := bootout(); err != nil {
		return err
	}
	if err := launchctl("bootstrap", guiDomain(), plist); err != nil {
		return err
	}
	fmt.Println("started " + agentLabel)
	return nil
}

func uninstall(args []string) error {
	o, err := agentFlags("uninstall", args)
	if err != nil {
		return err
	}
	if !o.noBootstrap {
		if err := bootout(); err != nil {
			return err
		}
	}
	plist := filepath.Join(o.agentsDir, agentFile)
	switch err := os.Remove(plist); {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Println("no LaunchAgent at " + plist)
	case err != nil:
		return err
	default:
		fmt.Println("removed " + plist + "; binaries, paired devices and files are kept")
	}
	return nil
}

// replaceFile renames a complete copy over path, so a running binary is never rewritten in place.
func replaceFile(path string, content io.Reader, mode os.FileMode) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(path), ".install-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temp.Name()))
		}
	}()
	_, err = io.Copy(temp, content)
	if err = errors.Join(err, temp.Chmod(mode), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func agentPlist(home string) []byte {
	text := func(value string) string {
		var b bytes.Buffer
		// Writing to a bytes.Buffer cannot fail.
		_ = xml.EscapeText(&b, []byte(value))
		return b.String()
	}
	logs := filepath.Join(home, "logs")
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>--home</string>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, agentLabel, text(filepath.Join(home, "bin", "name14d")), text(home),
		text(filepath.Join(logs, "name14d.out.log")), text(filepath.Join(logs, "name14d.err.log")))
}

func guiDomain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func bootout() error {
	service := guiDomain() + "/" + agentLabel
	// "print" exits non-zero for a service that is not loaded.
	err := exec.Command("launchctl", "print", service).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("launchctl print: %w", err)
	}
	return launchctl("bootout", service)
}

func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}
