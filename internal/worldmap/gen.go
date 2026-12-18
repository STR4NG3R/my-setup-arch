//go:build ignore

// gen.go rasterizes the Natural Earth 1:110m land polygons (public domain)
// into land.bin: a 360x180 bitmap, one bit per degree, row 0 at 90°N, column 0
// at 180°W, rows packed MSB first. Run `go generate ./internal/worldmap`; it
// downloads the GeoJSON unless a path is given as argument.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
)

const src = "https://raw.githubusercontent.com/nvkelso/natural-earth-vector/master/geojson/ne_110m_land.geojson"

type ring [][2]float64

func main() {
	var raw []byte
	var err error
	if len(os.Args) > 1 {
		raw, err = os.ReadFile(os.Args[1])
	} else {
		var resp *http.Response
		if resp, err = http.Get(src); err == nil {
			defer resp.Body.Close()
			raw, err = io.ReadAll(resp.Body)
		}
	}
	if err != nil {
		panic(err)
	}
	var doc struct {
		Features []struct {
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		panic(err)
	}
	var polys [][]ring // each polygon: outer ring + holes
	for _, f := range doc.Features {
		switch f.Geometry.Type {
		case "Polygon":
			var p []ring
			json.Unmarshal(f.Geometry.Coordinates, &p)
			polys = append(polys, p)
		case "MultiPolygon":
			var mp [][]ring
			json.Unmarshal(f.Geometry.Coordinates, &mp)
			polys = append(polys, mp...)
		}
	}
	bits := make([]byte, 360*180/8)
	land := 0
	for y := 0; y < 180; y++ {
		lat := 89.5 - float64(y)
		for x := 0; x < 360; x++ {
			lon := -179.5 + float64(x)
			if inAny(polys, lon, lat) {
				i := y*360 + x
				bits[i/8] |= 0x80 >> (i % 8)
				land++
			}
		}
	}
	if err := os.WriteFile("land.bin", bits, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("land.bin: %d polygons, %d of %d cells are land (%.0f%%)\n", len(polys), land, 360*180, float64(land)*100/(360*180))
}

// inAny applies the even-odd rule over every ring (holes included).
func inAny(polys [][]ring, x, y float64) bool {
	for _, p := range polys {
		in := false
		for _, r := range p {
			if inRing(r, x, y) {
				in = !in
			}
		}
		if in {
			return true
		}
	}
	return false
}

func inRing(r ring, x, y float64) bool {
	in := false
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		xi, yi, xj, yj := r[i][0], r[i][1], r[j][0], r[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}
