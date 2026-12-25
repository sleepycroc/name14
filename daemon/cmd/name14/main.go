// Command name14 manages phones through the daemon's private socket and installs the daemon.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/skip2/go-qrcode"
	"github.com/sleepycroc/name14/daemon/internal/admin"
	"github.com/sleepycroc/name14/daemon/internal/registry"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "install":
			return install(args[1:])
		case "uninstall":
			return uninstall(args[1:])
		}
	}
	var q admin.Request
	switch {
	case len(args) >= 2 && args[0] == "install-adapter" && args[1] == "dori-dock":
		return installAdapter(args[2:])
	case len(args) == 1 && args[0] == "status":
		q.Method = "status"
	case len(args) == 1 && args[0] == "devices":
		q.Method = "devices.list"
	case len(args) == 3 && args[0] == "devices" && args[1] == "revoke" && args[2] != "":
		q.Method = "devices.revoke"
		q.Params.ID = args[2]
	case (len(args) == 1 || len(args) == 2 && args[1] == "--dev") && args[0] == "pair":
		q.Method = "pair"
		q.Params.Dev = len(args) == 2
	default:
		return fmt.Errorf("usage: name14 pair [--dev] | devices [revoke <id-or-prefix>] | status\n       %s\n       %s\n       name14 install-adapter dori-dock [--bin PATH] [--dori-dock-home PATH]", installUsage, uninstallUsage)
	}
	home, err := registry.Home()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r, err := admin.Call(ctx, home, q)
	if err != nil {
		return err
	}
	switch q.Method {
	case "pair":
		qr, err := qrcode.New(r.Link, qrcode.Medium)
		if err != nil {
			return err
		}
		fmt.Println(qr.ToSmallString(false))
		fmt.Println(r.Link)
	case "devices.list":
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		if _, err := fmt.Fprintln(w, "ID\tNAME\tPLATFORM\tLAST SEEN\tRETENTION\tEXPIRY"); err != nil {
			return err
		}
		for _, d := range r.Devices {
			expiry, retention := "-", "forever"
			if days := d.Retention.Days; days > 0 {
				expiry = d.Seen.AddDate(0, 0, days).Format(time.RFC3339)
				retention = fmt.Sprintf("%dd idle", days)
			}
			name := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, d.Name)
			if _, err := fmt.Fprintf(w, "%.12s\t%s\t%s\t%s\t%s\t%s\n", d.ID, name, d.Platform, d.Seen.Format(time.RFC3339), retention, expiry); err != nil {
				return err
			}
		}
		return w.Flush()
	default:
		fmt.Println(r.Status)
	}
	return nil
}
