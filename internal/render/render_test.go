package render

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Set RENDER_DIR to keep the images for a look.
func check(t *testing.T, name string, b []byte, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("RENDER_DIR"); dir != "" {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIceberg(t *testing.T) {
	b, err := Iceberg("dave", [][]string{
		{"Parasite", "The Dark Knight", "Interstellar", "Pulp Fiction", "Fight Club", "Whiplash", "Dune", "Se7en", "Alien", "Heat", "Jaws"},
		{"Portrait of a Lady on Fire", "Perfect Blue", "Stalker", "Paris, Texas", "In the Mood for Love", "The Thing", "Aftersun"},
		{"Come and See", "Yi Yi", "A Brighter Summer Day", "Close-Up"},
		{"The Extremely Long Film Title That Goes On and On Beyond Any Reasonable Width for a Tier", "Wanda"},
		{"Out 1"}, nil,
	})
	check(t, "iceberg.png", b, err)
	b, err = Iceberg("empty", make([][]string, 6))
	check(t, "iceberg-empty.png", b, err)
}

func TestReceipt(t *testing.T) {
	r := Receipt{Name: "dave", Period: "December 2026", Date: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), Films: 14, Total: 1723, Avg: 3.86, Items: []Item{
		{"It's a Wonderful Life", 5, 130}, {"Amélie", 4.5, 122}, {"The Lord of the Rings: The Return of the King", 5, 201}, {"Unknown", 0, 0},
	}}
	b, err := DrawReceipt(r)
	check(t, "receipt.png", b, err)
	b, err = DrawReceipt(Receipt{Name: "x", Period: "y"})
	check(t, "receipt-empty.png", b, err)
}

func TestGrid(t *testing.T) {
	p := image.NewRGBA(image.Rect(0, 0, 342, 513))
	draw.Draw(p, p.Bounds(), image.NewUniform(color.RGBA{150, 60, 60, 255}), image.Point{}, draw.Src)
	b, err := Grid([]Tile{{"A", 4.5, p}, {"No Poster For This Film", 5, nil}, {"C", 0, p}, {"D", 0.5, nil}}, 3)
	check(t, "grid.png", b, err)
}
