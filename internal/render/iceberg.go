package render

import (
	"bytes"
	_ "embed"
	"image"
	"image/jpeg"
	"math"
	"sync"

	"github.com/fogleman/gg"
	"golang.org/x/image/draw"
)

// Cropped from https://commons.wikimedia.org/wiki/File:Iceberg.jpg, whose licence
// (CC BY-SA 3.0) requires the credit drawn on every picture.
//
//go:embed iceberg.jpg
var icebergJPEG []byte

const icebergCredit = "Iceberg: Uwe Kils & Wiska Bodo, CC BY-SA 3.0"

var icebergPhoto = sync.OnceValue(func() *image.RGBA {
	src, err := jpeg.Decode(bytes.NewReader(icebergJPEG))
	if err != nil {
		panic(err) // the photo is compiled in
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, image.Point{}, draw.Src)
	return img
})

const (
	bergWater = 336 // where the photo's waterline is
	bergTop   = 118 // below the heading
	bergLine  = 45  // text line height
	bergGap   = 42  // between titles on a line
)

// Iceberg writes film titles over the photo, the most popular tier above water
// and the rest sinking below it. Titles that do not fit are left out.
func Iceberg(name, period string, tiers [][]string) ([]byte, error) {
	photo := icebergPhoto()
	w, h := float64(photo.Rect.Dx()), float64(photo.Rect.Dy())
	dc := gg.NewContext(photo.Rect.Dx(), photo.Rect.Dy())
	copy(dc.Image().(*image.RGBA).Pix, photo.Pix)

	dc.SetFontFace(face(bold, 50))
	outlined(dc, fit(dc, name+"'s iceberg", w-80), w/2, 44, 3)
	dc.SetFontFace(face(bold, 27))
	outlined(dc, period, w/2, 90, 2)

	dc.SetFontFace(face(bold, 35))
	depth := (h - bergWater - 24) / float64(max(len(tiers)-1, 1))
	for i, titles := range tiers {
		top, height := float64(bergTop), float64(bergWater-bergTop)
		if i > 0 {
			top, height = bergWater+depth*float64(i-1), depth
		}
		if i > 1 {
			dc.SetRGBA(1, 1, 1, 0.3)
			dc.SetLineWidth(2)
			dc.DrawLine(0, top, w, top)
			dc.Stroke()
		}
		lines := pack(dc, titles, w-90, int(height/bergLine))
		for j, line := range lines {
			y := top + height/2 + (float64(j)-float64(len(lines)-1)/2)*bergLine
			total := -float64(bergGap)
			for _, t := range line {
				tw, _ := dc.MeasureString(t)
				total += tw + bergGap
			}
			x := (w - total) / 2
			for _, t := range line {
				tw, _ := dc.MeasureString(t)
				outlined(dc, t, x+tw/2, y, 2.5)
				x += tw + bergGap
			}
		}
	}

	dc.SetFontFace(face(bold, 15))
	dc.SetRGBA(1, 1, 1, 0.55)
	dc.DrawStringAnchored(icebergCredit, w-12, h-12, 1, 0)
	return encodeJPEG(dc)
}

// outlined draws white text with a dark edge, readable over ice and water alike.
func outlined(dc *gg.Context, s string, x, y, r float64) {
	dc.SetRGB(0.01, 0.03, 0.12)
	for i := range 8 {
		a := float64(i) * math.Pi / 4
		dc.DrawStringAnchored(s, x+r*math.Cos(a), y+r*math.Sin(a), 0.5, 0.35)
	}
	dc.SetRGB(1, 1, 1)
	dc.DrawStringAnchored(s, x, y, 0.5, 0.35)
}

// pack fills up to maxLines lines with titles.
func pack(dc *gg.Context, titles []string, width float64, maxLines int) [][]string {
	var lines [][]string
	var cur []string
	used := 0.0
	for _, t := range titles {
		t = fit(dc, t, width*0.55)
		w, _ := dc.MeasureString(t)
		if len(cur) > 0 && used+bergGap+w > width {
			lines = append(lines, cur)
			cur, used = nil, 0
			if len(lines) == maxLines {
				return lines
			}
		}
		if len(cur) > 0 {
			used += bergGap
		}
		cur = append(cur, t)
		used += w
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}
	return lines
}
