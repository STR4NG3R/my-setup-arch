package install

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

// Online reports whether archlinux.org answers over HTTPS.
func Online(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://archlinux.org", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// WifiDevices lists wireless interfaces.
func WifiDevices() []string {
	m, _ := filepath.Glob("/sys/class/net/*/wireless")
	var out []string
	for _, p := range m {
		out = append(out, filepath.Base(filepath.Dir(p)))
	}
	sort.Strings(out)
	return out
}

// Network is a visible WiFi network.
type Network struct {
	SSID     string
	Security string // "open", "psk", "8021x"
	Signal   string
}

// ParseNetworks parses `iwctl station <dev> get-networks` output.
func ParseNetworks(out string) []Network {
	var nets []Network
	seps := 0
	row := regexp.MustCompile(`^(.*?)\s{2,}(\S+)\s+(\S+)$`)
	for _, line := range strings.Split(ansiRe.ReplaceAllString(out, ""), "\n") {
		t := strings.TrimRight(line, " \r")
		if strings.HasPrefix(strings.TrimSpace(t), "---") {
			seps++
			continue
		}
		if seps < 2 || strings.TrimSpace(t) == "" {
			continue
		}
		t = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), ">"))
		// Security and signal are single tokens at the right edge, so SSIDs
		// that contain runs of spaces still parse.
		if m := row.FindStringSubmatch(t); m != nil {
			nets = append(nets, Network{SSID: m[1], Security: m[2], Signal: m[3]})
		}
	}
	return nets
}

// WifiScan scans and returns the visible networks of dev.
func WifiScan(ctx context.Context, dev string) ([]Network, error) {
	exec.CommandContext(ctx, "rfkill", "unblock", "wifi").Run()
	exec.CommandContext(ctx, "iwctl", "station", dev, "scan").Run()
	select {
	case <-time.After(3 * time.Second):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	out, err := exec.CommandContext(ctx, "iwctl", "station", dev, "get-networks").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("iwctl: %w: %s", err, strings.TrimSpace(string(out)))
	}
	nets := ParseNetworks(string(out))
	if len(nets) == 0 {
		return nil, errors.New("no networks found")
	}
	return nets, nil
}

// WifiConnect joins a network with iwd. The passphrase goes through iwctl's
// argv, visible to other local processes only for the length of the call; on
// the live ISO that is the installing user.
func WifiConnect(ctx context.Context, dev, ssid, pass string) error {
	args := []string{}
	if pass != "" {
		args = append(args, "--passphrase", pass)
	}
	args = append(args, "station", dev, "connect", ssid)
	if out, err := exec.CommandContext(ctx, "iwctl", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("could not connect: %s", strings.TrimSpace(ansiRe.ReplaceAllString(string(out), "")))
	}
	for i := 0; i < 15; i++ {
		if Online(ctx) {
			return nil
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("connected to the WiFi network but there is no Internet access (wrong password or captive portal?)")
}

var localeLineRe = regexp.MustCompile(`^#?\s*([a-z]{2,3}_[A-Z]{2}(?:@\w+)?\.UTF-8)\s+UTF-8\s*$`)

// ParseLocales returns the UTF-8 locales listed in a locale.gen file.
func ParseLocales(genFile string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range strings.Split(genFile, "\n") {
		if m := localeLineRe.FindStringSubmatch(l); m != nil && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// Locales lists the locales available for installation.
func Locales() ([]string, error) {
	b, err := os.ReadFile("/etc/locale.gen")
	if err != nil {
		return nil, err
	}
	return ParseLocales(string(b)), nil
}

// Keymaps lists console keymaps (localectl, falling back to the kbd tree).
func Keymaps(ctx context.Context) ([]string, error) {
	if out, err := exec.CommandContext(ctx, "localectl", "list-keymaps", "--no-pager").Output(); err == nil {
		if l := strings.Fields(string(out)); len(l) > 0 {
			return l, nil
		}
	}
	var out []string
	err := filepath.WalkDir("/usr/share/kbd/keymaps", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if n := d.Name(); strings.HasSuffix(n, ".map.gz") {
			out = append(out, strings.TrimSuffix(n, ".map.gz"))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// LoadKeys applies a console keymap to the running live system.
func LoadKeys(ctx context.Context, keymap string) error {
	return exec.CommandContext(ctx, "loadkeys", keymap).Run()
}

// Timezones lists IANA zones (timedatectl, falling back to /usr/share/zoneinfo).
func Timezones(ctx context.Context) ([]string, error) {
	if out, err := exec.CommandContext(ctx, "timedatectl", "list-timezones", "--no-pager").Output(); err == nil {
		if l := strings.Fields(string(out)); len(l) > 0 {
			return l, nil
		}
	}
	root := "/usr/share/zoneinfo"
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if strings.Contains(rel, "/") && !strings.HasPrefix(rel, "posix") && !strings.HasPrefix(rel, "right") {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}
