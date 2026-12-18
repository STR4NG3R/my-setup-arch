package ui

import "testing"

func TestBarWidths(t *testing.T) {
	cases := [][]int{
		{1024, 150 * 1024, 349 * 1024},
		{1, 1000000},    // a tiny partition must still be visible
		{512, 512, 512}, // ties
		{100},
		{0, 5, 0, 5},
	}
	for _, sizes := range cases {
		for _, width := range []int{10, 37, 80} {
			w := barWidths(sizes, width)
			sum := 0
			for i, x := range w {
				sum += x
				if sizes[i] > 0 && x < 1 && width >= len(sizes) {
					t.Errorf("%v/%d: segment %d vanished: %v", sizes, width, i, w)
				}
			}
			if sum != width {
				t.Errorf("%v/%d: widths %v add up to %d", sizes, width, w, sum)
			}
		}
	}
}

func TestSize(t *testing.T) {
	if size(512) != "512 MiB" || size(1536) != "1.5 GiB" {
		t.Fatal(size(512), size(1536))
	}
}
