package render

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/fogleman/gg"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
)

type Frame struct {
	Title  string
	Rating float64
	Still  image.Image // landscape picture, may be nil
	Poster image.Image // stands in for a missing still, may be nil
}

const (
	stripW     = 1600 // width of the whole picture, whatever the number of frames
	frameRatio = 2.39 // width to height, as in anamorphic widescreen
)

// Filmstrip lays frames out on lengths of film, perRow to each.
func Filmstrip(frames []Frame, perRow int) ([]byte, error) {
	rows := max((len(frames)+perRow-1)/perRow, 1)
	// Everything scales with the frame, so a strip looks the same at any size.
	pitch := float64(stripW) / float64(perRow)
	u := pitch / 100
	gap := math.Round(3 * u) // the bar between two frames
	fw := pitch - gap
	fh := math.Round(fw / frameRatio)
	band := math.Round(8.5 * u) // holds the sprocket holes
	cut := math.Round(1.8 * u)  // between lengths of film
	length := fh + 2*band
	dc := gg.NewContext(stripW, int(length*float64(rows)+cut*float64(rows-1)))
	dc.SetRGB255(236, 232, 222)
	dc.Clear()
	canvas := dc.Image().(*image.RGBA)
	title, small, edge := face(bold, 5*u), face(bold, 4.6*u), face(bold, 2.3*u)

	for row := range rows {
		top := float64(row) * (length + cut)
		dc.SetRGB255(16, 14, 13)
		dc.DrawRectangle(0, top, stripW, length)
		dc.Fill()

		dc.SetRGB255(236, 232, 222)
		const holes = 8 // per frame
		step := pitch / holes
		for i := range holes * perRow {
			x := (float64(i) + 0.5) * step
			for _, y := range []float64{top + band*0.62, top + length - band*0.62} {
				dc.DrawRoundedRectangle(x-step*0.27, y-band*0.24, step*0.54, band*0.48, band*0.12)
			}
		}
		dc.Fill()

		for col := range perRow {
			i := row*perRow + col
			x, y := math.Round(float64(col)*pitch+gap/2), top+band
			// Frame numbers along the edge, as printed on film stock.
			dc.SetFontFace(edge)
			dc.SetRGB255(232, 160, 60)
			dc.DrawStringAnchored(fmt.Sprintf("%d", i+1), x+0.5*u, top+band*0.17, 0, 0.35)
			dc.DrawStringAnchored(fmt.Sprintf("%dA", i+1), x+fw/2, top+band*0.17, 0, 0.35)

			box := image.Rect(int(x), int(y), int(x+fw), int(y+fh))
			dc.SetRGB255(34, 31, 30) // unexposed
			dc.DrawRectangle(x, y, fw, fh)
			dc.Fill()
			if i >= len(frames) {
				continue
			}
			f := frames[i]
			switch {
			case f.Still != nil:
				cover(canvas, box, f.Still, 0.35)
			case f.Poster != nil:
				cover(canvas, box, f.Poster, 0.3)
				dc.SetRGBA(0, 0, 0, 0.72)
				dc.DrawRectangle(x, y, fw, fh)
				dc.Fill()
				b := f.Poster.Bounds()
				w := int(fh * float64(b.Dx()) / float64(b.Dy()))
				mid := (box.Min.X + box.Max.X) / 2
				draw.CatmullRom.Scale(canvas, image.Rect(mid-w/2, box.Min.Y, mid+w-w/2, box.Max.Y), f.Poster, b, draw.Src, nil)
			}
			caption(dc, f, x, y, fw, fh, u, title, small)
		}
	}
	return encodeJPEG(dc)
}

// Banner crops a picture to the shape of a Discord profile banner.
func Banner(pic image.Image) ([]byte, error) {
	dc := gg.NewContext(1360, 480) // twice the size Discord recommends
	canvas := dc.Image().(*image.RGBA)
	cover(canvas, canvas.Bounds(), pic, 0.35)
	return encodeJPEG(dc)
}

// cover fills box with as much of src as fits its shape. Focus says which part to
// keep when the top and bottom are cut: 0 is the top, 1 the bottom.
func cover(dst *image.RGBA, box image.Rectangle, src image.Image, focus float64) {
	b := src.Bounds()
	want := float64(box.Dx()) / float64(box.Dy())
	if h := int(float64(b.Dx()) / want); h < b.Dy() {
		b.Min.Y += int(float64(b.Dy()-h) * focus)
		b.Max.Y = b.Min.Y + h
	} else {
		w := int(float64(b.Dy()) * want)
		b.Min.X += (b.Dx() - w) / 2
		b.Max.X = b.Min.X + w
	}
	draw.CatmullRom.Scale(dst, box, src, b, draw.Src, nil)
}

// caption puts a film's title and rating along the bottom of its frame, or the
// title in the middle when there is no picture.
func caption(dc *gg.Context, f Frame, x, y, w, h, u float64, title, small font.Face) {
	pad := 3 * u
	blank := f.Still == nil && f.Poster == nil
	if !blank {
		shade := gg.NewLinearGradient(0, y+h*0.5, 0, y+h)
		shade.AddColorStop(0, color.RGBA{})
		shade.AddColorStop(1, color.RGBA{A: 215})
		dc.SetFillStyle(shade)
		dc.DrawRectangle(x, y+h*0.5, w, h*0.5)
		dc.Fill()
	}
	room, base := w-2*pad, y+h-3.4*u
	if f.Rating > 0 {
		dc.SetFontFace(small)
		dc.SetRGB(1, 1, 1)
		s := fmt.Sprintf("%.1f", f.Rating)
		tw, _ := dc.MeasureString(s)
		dc.DrawString(s, x+w-pad-tw, base)
		dc.SetRGB255(0, 224, 84)
		star(dc, x+w-pad-tw-3.2*u, base-1.6*u, 2.3*u)
		room -= tw + 8*u
	}
	dc.SetFontFace(title)
	dc.SetRGB(1, 1, 1)
	if !blank {
		dc.DrawString(fit(dc, f.Title, room), x+pad, base)
		return
	}
	lines := dc.WordWrap(f.Title, w-4*pad)
	lines = lines[:min(3, len(lines))]
	for i, l := range lines {
		dc.DrawStringAnchored(fit(dc, l, w-2*pad), x+w/2, y+h*0.45+(float64(i)-float64(len(lines)-1)/2)*6.4*u, 0.5, 0.35)
	}
}
