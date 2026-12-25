package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/sleepycroc/name14/daemon/internal/adapterhost"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func installAdapter(args []string) error {
	flags := flag.NewFlagSet("install-adapter dori-dock", flag.ContinueOnError)
	binary := flags.String("bin", "", "path to name14-adapter-dori-dock")
	dockHome := flags.String("dori-dock-home", "", "isolated dori-dock home")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected install-adapter argument")
	}
	home, err := registry.Home()
	if err != nil {
		return err
	}
	const name = "name14-adapter-dori-dock"
	if *binary == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		*binary = filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(*binary); errors.Is(err, os.ErrNotExist) {
			*binary = name
		}
	}
	bin, err := exec.LookPath(*binary)
	if err != nil {
		return err
	}
	bin, err = filepath.Abs(bin)
	if err != nil {
		return err
	}
	env := map[string]string{}
	if *dockHome != "" {
		path, err := filepath.Abs(*dockHome)
		if err != nil {
			return err
		}
		env["DORI_DOCK_HOME"] = path
	}
	manifest := adapterhost.Manifest{App: adapterhost.App{ID: "dori-dock", Contract: "chat@1"}, Command: []string{bin}, Env: env}
	dir := filepath.Join(home, "adapters")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".install-*")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "dori-dock.json")
	err = json.NewEncoder(tmp).Encode(manifest)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	fmt.Println(path)
	return nil
}
