// Package pkgfile reads the *.packages lists (one or more names per line,
// "#" starts a comment).
package pkgfile

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// Parse returns every package name found in r.
func Parse(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		out = append(out, strings.Fields(line)...)
	}
	return out, sc.Err()
}

// Load reads packages/<name>.packages for each name and returns the union,
// without duplicates and keeping first-seen order.
func Load(fsys fs.FS, names ...string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		f, err := fsys.Open("packages/" + n + ".packages")
		if err != nil {
			return nil, fmt.Errorf("lista de paquetes %q: %w", n, err)
		}
		pk, err := Parse(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("lista de paquetes %q: %w", n, err)
		}
		for _, p := range pk {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out, nil
}
