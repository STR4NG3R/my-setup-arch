package worldmap

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestLand(t *testing.T) {
	land := map[string][2]float64{"Mexico City": {19.4, -99.1}, "Paris": {48.9, 2.3}, "Nairobi": {-1.3, 36.8}, "Central Australia": {-25.0, 135.0}, "Moscow": {55.7, 37.6}}
	sea := map[string][2]float64{"Pacific": {0, -140}, "Atlantic": {30, -40}, "Indian": {-20, 80}}
	for n, c := range land {
		if !Land(c[0], c[1]) {
			t.Errorf("%s should be land", n)
		}
	}
	for n, c := range sea {
		if Land(c[0], c[1]) {
			t.Errorf("%s should be sea", n)
		}
	}
}

func TestParseZoneTab(t *testing.T) {
	tab := "# c\nMX\t+1924-09909\tAmerica/Mexico_City\tCentral Mexico\nAR\t-3436-05827\tAmerica/Argentina/Buenos_Aires\nRU\t+5545+03735\tEurope/Moscow\nUS\t+404251-0740023\tAmerica/New_York\n"
	z := ParseZoneTab(tab)
	near := func(a, b float64) bool { return a-b < 0.02 && b-a < 0.02 }
	if c := z["America/Mexico_City"]; !near(c.Lat, 19.4) || !near(c.Lon, -99.15) {
		t.Fatalf("%+v", c)
	}
	if c := z["America/Argentina/Buenos_Aires"]; !near(c.Lat, -34.6) || !near(c.Lon, -58.45) {
		t.Fatalf("%+v", c)
	}
	if c := z["America/New_York"]; !near(c.Lat, 40.714) || !near(c.Lon, -74.007) {
		t.Fatalf("seconds: %+v", c)
	}
	if z["America/Mexico_City"].String() != "19.4°N 99.2°W" {
		t.Fatal(z["America/Mexico_City"].String())
	}
}

func TestRender(t *testing.T) {
	for _, cols := range []int{40, 64, 78} {
		out := Render(cols, 19.4, -99.1, true)
		lines := strings.Split(out, "\n")
		if len(lines) != Rows(cols) {
			t.Fatalf("%d cols: %d lines, want %d", cols, len(lines), Rows(cols))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w != cols {
				t.Fatalf("%d cols: line %d is %d wide", cols, i, w)
			}
		}
		if strings.Count(out, "●") != 1 {
			t.Fatal("exactly one marker")
		}
	}
	if strings.Contains(Render(64, 0, 0, false), "●") {
		t.Fatal("no marker when mark is false")
	}
	// The marker lands in the right part of the map: Sydney is east and south.
	x, y := cellOf(-33.9, 151.2, 64, Rows(64))
	if x < 56 || y < Rows(64)/2 {
		t.Fatalf("Sydney at %d,%d", x, y)
	}
}

// Every zone of the system list gets a place: exact for real zones (also the
// ones zone1970.tab merged, through zone.tab and the aliases), by UTC offset
// for the generic ones.
func TestLocateCoversTheList(t *testing.T) {
	out, err := exec.Command("timedatectl", "list-timezones", "--no-pager").Output()
	if err != nil {
		t.Skip("timedatectl not available")
	}
	var none, offset []string
	for _, z := range strings.Fields(string(out)) {
		switch _, k := Locate(z); k {
		case NoPlace:
			none = append(none, z)
		case ByOffset:
			offset = append(offset, z)
			generic := map[string]bool{"Factory": true, "GMT": true, "Greenwich": true, "UCT": true, "Universal": true, "Zulu": true}
			if !strings.HasPrefix(z, "Etc/") && !strings.Contains(z, "UTC") && !strings.ContainsAny(z, "0123456789") && !generic[z] {
				t.Errorf("%s should have an exact place", z)
			}
		}
	}
	if len(none) > 0 {
		t.Errorf("no place for %v", none)
	}
	if c, k := Locate("Africa/Accra"); k != Exact || c.Lon > 0 {
		t.Errorf("Africa/Accra (merged in zone1970.tab): %v %v", c, k)
	}
	if c, k := Locate("Etc/GMT+5"); k != ByOffset || c.Lon != -75 {
		t.Errorf("Etc/GMT+5 is UTC-5: %v %v", c, k)
	}
	if c, k := Locate("US/Eastern"); k != Exact || c.Lat < 40 || c.Lat > 41 {
		t.Errorf("US/Eastern is an alias of New York: %v %v", c, k)
	}
}
