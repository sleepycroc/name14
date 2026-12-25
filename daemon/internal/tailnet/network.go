package tailnet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

func command(ctx context.Context, args ...string) ([]byte, error) {
	bin := "/usr/local/bin/tailscale"
	if _, err := os.Stat(bin); os.IsNotExist(err) {
		bin = "tailscale"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, bin, args...).Output()
}

func IPv4(ctx context.Context) (netip.Addr, error) {
	raw, err := command(ctx, "ip", "-4")
	if err != nil {
		return netip.Addr{}, fmt.Errorf("tailscale ip: %w", err)
	}
	return netip.ParseAddr(strings.TrimSpace(string(raw)))
}

func DNS(ctx context.Context) string {
	raw, err := command(ctx, "status", "--json")
	var status struct{ Self struct{ DNSName string } }
	if err != nil || json.Unmarshal(raw, &status) != nil {
		return ""
	}
	return strings.TrimSuffix(status.Self.DNSName, ".")
}

func Addresses(ip netip.Addr, interfaces []netip.Addr, loopback bool) ([]string, error) {
	if loopback {
		return []string{"127.0.0.1"}, nil
	}
	if netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		for _, addr := range interfaces {
			if addr == ip {
				return []string{ip.String(), "127.0.0.1"}, nil
			}
		}
	}
	return nil, fmt.Errorf("no local Tailscale IPv4")
}
