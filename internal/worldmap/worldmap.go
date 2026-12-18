// Package worldmap draws a small world map with Braille characters (2x4
// dots per cell) and marks a point on it, for the time zone picker.
package worldmap

import (
	_ "embed"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/lipgloss"
)

//go:generate go run gen.go

//go:embed land.bin
var land []byte // 360x180, one bit per degree (see gen.go)

// Visible latitudes: Antarctica and the far north are cut to save rows.
const (
	north = 84.0
	south = -60.0
)

// Land reports whether the 1° cell containing lat/lon is land.
func Land(lat, lon float64) bool {
	y := int(math.Floor(90 - lat))
	x := int(math.Floor(lon + 180))
	if y < 0 || y >= 180 {
		return false
	}
	x = ((x % 360) + 360) % 360
	i := y*360 + x
	return land[i/8]&(0x80>>(i%8)) != 0
}

// Rows returns how many text rows a map of the given width takes, keeping
// the proportions of the projection.
func Rows(cols int) int {
	dotsW := float64(cols * 2)
	dotsH := dotsW * (north - south) / 360
	return int(math.Round(dotsH / 4))
}

// braille dot bits, by column (0,1) and row (0..3) inside a cell.
var dotBit = [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}

var (
	landStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#565f89"))
	markerStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e")).Bold(true)
)

// cellOf returns the text cell of a lat/lon on a map of cols x rows.
func cellOf(lat, lon float64, cols, rows int) (int, int) {
	cx := int((lon + 180) / 360 * float64(cols))
	cy := int((north - lat) / (north - south) * float64(rows))
	return min(max(cx, 0), cols-1), min(max(cy, 0), rows-1)
}

// Render draws the map cols wide. When mark is true, a marker is drawn at
// lat/lon.
func Render(cols int, lat, lon float64, mark bool) string {
	rows := Rows(cols)
	mx, my := -1, -1
	if mark {
		mx, my = cellOf(lat, lon, cols, rows)
	}
	dotsW, dotsH := cols*2, rows*4
	var b strings.Builder
	for cy := 0; cy < rows; cy++ {
		var line strings.Builder
		for cx := 0; cx < cols; cx++ {
			if cx == mx && cy == my {
				line.WriteString(markerStyle.Render("●"))
				continue
			}
			r := rune(0x2800)
			for dx := 0; dx < 2; dx++ {
				for dy := 0; dy < 4; dy++ {
					px, py := cx*2+dx, cy*4+dy
					plon := -180 + (float64(px)+0.5)*360/float64(dotsW)
					plat := north - (float64(py)+0.5)*(north-south)/float64(dotsH)
					if Land(plat, plon) {
						r |= dotBit[dx][dy]
					}
				}
			}
			line.WriteRune(r)
		}
		b.WriteString(landStyle.Render(line.String()))
		if cy < rows-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// Coord is a position in degrees.
type Coord struct{ Lat, Lon float64 }

var coordRe = regexp.MustCompile(`^([+-]\d{4}(?:\d{2})?)([+-]\d{5}(?:\d{2})?)$`)

// parseISO6709 reads tzdata coordinates: ±DDMM[SS]±DDDMM[SS].
func parseISO6709(s string) (Coord, bool) {
	m := coordRe.FindStringSubmatch(s)
	if m == nil {
		return Coord{}, false
	}
	conv := func(v string, degDigits int) float64 {
		sign := 1.0
		if v[0] == '-' {
			sign = -1
		}
		v = v[1:]
		d, _ := strconv.Atoi(v[:degDigits])
		mi, _ := strconv.Atoi(v[degDigits : degDigits+2])
		sec := 0
		if len(v) > degDigits+2 {
			sec, _ = strconv.Atoi(v[degDigits+2:])
		}
		return sign * (float64(d) + float64(mi)/60 + float64(sec)/3600)
	}
	return Coord{Lat: conv(m[1], 2), Lon: conv(m[2], 3)}, true
}

// ParseZoneTab maps zone names to their coordinates (zone1970.tab format).
func ParseZoneTab(text string) map[string]Coord {
	out := map[string]Coord{}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) < 3 {
			continue
		}
		if c, ok := parseISO6709(f[1]); ok {
			out[f[2]] = c
		}
	}
	return out
}

// Files of tzdata (all on the Arch ISO). zone1970.tab has one entry per
// time zone since 1970; zone.tab keeps one per country, which covers zones
// that zone1970.tab merged; tzdata.zi lists the aliases ("L target alias").
var (
	ZoneTab1970 = "/usr/share/zoneinfo/zone1970.tab"
	ZoneTabCC   = "/usr/share/zoneinfo/zone.tab"
	TZDataZi    = "/usr/share/zoneinfo/tzdata.zi"
)

var (
	zones     map[string]Coord
	links     map[string]string
	zonesOnce sync.Once
)

// ParseLinks reads the aliases of a tzdata.zi file.
func ParseLinks(text string) map[string]string {
	out := map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[0] == "L" {
			out[f[2]] = f[1]
		}
	}
	return out
}

func loadZones() {
	zones, links = map[string]Coord{}, map[string]string{}
	for _, p := range []string{ZoneTabCC, ZoneTab1970} { // zone1970 wins on overlaps
		if b, err := os.ReadFile(p); err == nil {
			for z, c := range ParseZoneTab(string(b)) {
				zones[z] = c
			}
		}
	}
	if b, err := os.ReadFile(TZDataZi); err == nil {
		links = ParseLinks(string(b))
	}
}

// Kind says how a zone was placed on the map.
type Kind int

const (
	NoPlace  Kind = iota
	Exact         // the zone's city, from tzdata
	ByOffset      // generic zone (UTC, Etc/GMT+5, EST5EDT): equator at its UTC offset
)

// Locate returns where to mark a time zone.
func Locate(zone string) (Coord, Kind) {
	zonesOnce.Do(loadZones)
	z := zone
	for i := 0; i < 8; i++ { // follow aliases
		if c, ok := zones[z]; ok {
			return c, Exact
		}
		next, ok := links[z]
		if !ok {
			break
		}
		z = next
	}
	if loc, err := time.LoadLocation(zone); err == nil {
		_, off := time.Now().In(loc).Zone()
		lon := float64(off) / 3600 * 15
		if lon > 180 {
			lon -= 360
		}
		return Coord{Lat: 0, Lon: lon}, ByOffset
	}
	return Coord{}, NoPlace
}

// ZoneCoord returns the exact position of a zone, if tzdata has one.
func ZoneCoord(zone string) (Coord, bool) {
	c, k := Locate(zone)
	return c, k == Exact
}

// String formats a coordinate as 19.4°N 99.2°W.
func (c Coord) String() string {
	ns, ew := "N", "E"
	if c.Lat < 0 {
		ns = "S"
	}
	if c.Lon < 0 {
		ew = "W"
	}
	return fmt.Sprintf("%.1f°%s %.1f°%s", math.Abs(c.Lat), ns, math.Abs(c.Lon), ew)
}
