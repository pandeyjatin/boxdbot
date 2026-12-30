// Package render draws the bot's images.
package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"time"

	"github.com/fogleman/gg"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
)

var regular, bold, mono, monoBold = parse(goregular.TTF), parse(gobold.TTF), parse(gomono.TTF), parse(gomonobold.TTF)

func parse(ttf []byte) *opentype.Font {
	f, err := opentype.Parse(ttf)
	if err != nil {
		panic(err) // the fonts are compiled in
	}
	return f
}

// Faces are not safe for concurrent use, so each drawing makes its own.
func face(f *opentype.Font, size float64) font.Face {
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	return fc
}

func encode(dc *gg.Context) ([]byte, error) {
	var b bytes.Buffer
	err := png.Encode(&b, dc.Image())
	return b.Bytes(), err
}

func fit(dc *gg.Context, s string, width float64) string {
	if w, _ := dc.MeasureString(s); w <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		t := strings.TrimSpace(string(r)) + "…"
		if w, _ := dc.MeasureString(t); w <= width {
			return t
		}
	}
	return "…"
}

// ---- iceberg ----

const (
	bergW    = 1000
	bergHead = 90
	bergTier = 180
)

// half-width of the ice at each tier boundary, from the tip down
var bergEdge = []float64{70, 300, 455, 470, 420, 300, 90}

// Iceberg draws up to six tiers of titles, most popular at the tip.
func Iceberg(name string, tiers [][]string) ([]byte, error) {
	n := min(len(tiers), len(bergEdge)-1)
	h := bergHead + bergTier*n + 40
	dc := gg.NewContext(bergW, h)
	water := float64(bergHead + bergTier)

	sky := gg.NewLinearGradient(0, 0, 0, water)
	sky.AddColorStop(0, color.RGBA{120, 178, 222, 255})
	sky.AddColorStop(1, color.RGBA{205, 230, 245, 255})
	dc.SetFillStyle(sky)
	dc.DrawRectangle(0, 0, bergW, water)
	dc.Fill()
	sea := gg.NewLinearGradient(0, water, 0, float64(h))
	sea.AddColorStop(0, color.RGBA{28, 110, 160, 255})
	sea.AddColorStop(0.5, color.RGBA{10, 48, 92, 255})
	sea.AddColorStop(1, color.RGBA{2, 8, 24, 255})
	dc.SetFillStyle(sea)
	dc.DrawRectangle(0, water, bergW, float64(h)-water)
	dc.Fill()

	// The outline gets a jag between boundaries so it reads as ice.
	var left, right []gg.Point
	for i := 0; i <= n; i++ {
		y := float64(bergHead + bergTier*i)
		left = append(left, gg.Point{X: bergW/2 - bergEdge[i], Y: y})
		right = append(right, gg.Point{X: bergW/2 + bergEdge[i], Y: y})
		if i < n {
			mid := (bergEdge[i] + bergEdge[i+1]) / 2
			left = append(left, gg.Point{X: bergW/2 - mid - 14, Y: y + bergTier*0.45})
			right = append(right, gg.Point{X: bergW/2 + mid + 10, Y: y + bergTier*0.6})
		}
	}
	ice := gg.NewLinearGradient(0, bergHead, 0, float64(h))
	ice.AddColorStop(0, color.RGBA{250, 253, 255, 255})
	line := (water - bergHead) / float64(h-bergHead)
	ice.AddColorStop(line-0.001, color.RGBA{214, 234, 246, 255})
	ice.AddColorStop(line, color.RGBA{96, 160, 200, 255})
	ice.AddColorStop(0.6, color.RGBA{36, 86, 134, 255})
	ice.AddColorStop(1, color.RGBA{14, 34, 66, 255})
	dc.SetFillStyle(ice)
	for _, p := range left {
		dc.LineTo(p.X, p.Y)
	}
	for i := len(right) - 1; i >= 0; i-- {
		dc.LineTo(right[i].X, right[i].Y)
	}
	dc.ClosePath()
	dc.Fill()

	dc.SetLineWidth(1.5)
	for i := 1; i < n; i++ {
		dc.SetRGBA(1, 1, 1, 0.35)
		if i == 1 {
			dc.SetRGBA(1, 1, 1, 0.9)
		}
		y := float64(bergHead + bergTier*i)
		dc.DrawLine(0, y, bergW, y)
		dc.Stroke()
	}

	dc.SetFontFace(face(bold, 32))
	dc.SetRGB255(16, 42, 67)
	dc.DrawStringAnchored(fit(dc, name+"'s film iceberg", bergW-60), bergW/2, 42, 0.5, 0.5)

	titles := face(bold, 21)
	for i := 0; i < n; i++ {
		top := float64(bergHead + bergTier*i)
		dc.SetFontFace(titles)
		lines := flow(dc, tiers[i], bergW-120, 5)
		for j, line := range lines {
			y := top + bergTier/2 + (float64(j)-float64(len(lines)-1)/2)*31
			x := bergW / 2.0
			if i == 0 {
				dc.SetRGB255(16, 42, 67)
			} else {
				dc.SetRGBA(0, 0, 0, 0.55)
				dc.DrawStringAnchored(line, x+1.5, y+1.5, 0.5, 0.5)
				dc.SetRGB(1, 1, 1)
			}
			dc.DrawStringAnchored(line, x, y, 0.5, 0.5)
		}
		if len(tiers[i]) == 0 {
			dc.SetFontFace(face(regular, 18))
			dc.SetRGBA(1, 1, 1, 0.6)
			if i == 0 {
				dc.SetRGBA255(16, 42, 67, 170)
			}
			dc.DrawStringAnchored("nothing here yet", bergW/2, top+bergTier/2, 0.5, 0.5)
		}
	}
	return encode(dc)
}

// flow packs titles into centred lines, dropping what does not fit.
func flow(dc *gg.Context, titles []string, width float64, maxLines int) []string {
	const gap = "   ·   "
	var lines []string
	cur := ""
	for _, t := range titles {
		t = fit(dc, t, width*0.6)
		next := t
		if cur != "" {
			next = cur + gap + t
		}
		if w, _ := dc.MeasureString(next); w <= width {
			cur = next
			continue
		}
		lines = append(lines, cur)
		if len(lines) == maxLines {
			return lines
		}
		cur = t
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// ---- receipt ----

type Item struct {
	Title   string
	Rating  float64
	Minutes int
}

type Receipt struct {
	Name   string
	Period string
	Date   time.Time
	Items  []Item // shown lines
	Films  int    // totals cover every film, not only those shown
	Total  int    // minutes
	Avg    float64
}

const receiptCols = 38

func Runtime(min int) string {
	if min <= 0 {
		return "--:--"
	}
	return fmt.Sprintf("%d:%02d", min/60, min%60)
}

func columns(left, right string) string {
	room := receiptCols - len([]rune(right)) - 1
	l := []rune(left)
	if len(l) > room {
		l = append(l[:room-1], '…')
	}
	return string(l) + strings.Repeat(" ", receiptCols-len(l)-len([]rune(right))) + right
}

func DrawReceipt(r Receipt) ([]byte, error) {
	type line struct {
		text   string
		bold   bool
		centre bool
	}
	rule := line{text: strings.Repeat("-", receiptCols)}
	lines := []line{
		{"BOXDBOT CINEMA", true, true},
		{strings.ToUpper(r.Period), false, true},
		{},
		{text: "ORDER FOR " + strings.ToUpper(r.Name)},
		{text: strings.ToUpper(r.Date.Format("Monday, January 2, 2006"))},
		rule,
		{text: columns("NO. FILM", "TIME"), bold: true},
		rule,
	}
	for i, it := range r.Items {
		lines = append(lines, line{text: columns(fmt.Sprintf("%02d  %s", i+1, strings.ToUpper(it.Title)), Runtime(it.Minutes))})
		if it.Rating > 0 {
			lines = append(lines, line{text: fmt.Sprintf("    RATED %.1f / 5", it.Rating)})
		}
	}
	if more := r.Films - len(r.Items); more > 0 {
		lines = append(lines, line{text: fmt.Sprintf("    + %d MORE", more)})
	}
	lines = append(lines, rule, line{text: columns("FILM COUNT:", fmt.Sprint(r.Films))})
	if r.Avg > 0 {
		lines = append(lines, line{text: columns("AVERAGE RATING:", fmt.Sprintf("%.2f", r.Avg))})
	}
	lines = append(lines,
		line{text: columns("TOTAL TIME:", Runtime(r.Total)), bold: true},
		rule, line{},
		line{"THANK YOU FOR WATCHING!", false, true},
	)

	const size, lead, margin, tooth = 20.0, 28.0, 40.0, 10.0
	plain, strong := face(mono, size), face(monoBold, size)
	probe := gg.NewContext(1, 1)
	probe.SetFontFace(plain)
	textW, _ := probe.MeasureString(rule.text)
	const barH = 60.0
	w := textW + margin*2
	h := margin*2 + lead*float64(len(lines)) + barH + 30
	dc := gg.NewContext(int(math.Ceil(w)), int(math.Ceil(h)))

	// Torn top and bottom edges on a transparent background.
	dc.MoveTo(0, tooth)
	steps := int(w / tooth)
	for i := 0; i <= steps; i++ {
		dc.LineTo(float64(i)*w/float64(steps), tooth*float64(i%2))
	}
	for i := steps; i >= 0; i-- {
		dc.LineTo(float64(i)*w/float64(steps), h-tooth*float64(i%2))
	}
	dc.ClosePath()
	dc.SetRGB255(250, 248, 240)
	dc.Fill()

	dc.SetRGB255(30, 30, 34)
	y := margin + size
	for _, l := range lines {
		dc.SetFontFace(plain)
		if l.bold {
			dc.SetFontFace(strong)
		}
		if l.centre {
			dc.DrawStringAnchored(fit(dc, l.text, textW), w/2, y, 0.5, 0)
		} else {
			dc.DrawString(fit(dc, l.text, textW+1), margin, y)
		}
		y += lead
	}
	// Decorative bars, varied by name so receipts differ.
	seed := uint32(2166136261)
	for _, c := range r.Name + r.Period {
		seed = (seed ^ uint32(c)) * 16777619
	}
	for x := margin + 20; x < w-margin-20; {
		seed = seed*1664525 + 1013904223
		bar := float64(1 + seed>>16%4)
		dc.DrawRectangle(x, y-8, bar, barH)
		dc.Fill()
		x += bar + float64(2+seed>>20%3)
	}
	return encode(dc)
}

// ---- grid ----

type Tile struct {
	Title  string
	Rating float64
	Poster image.Image // may be nil
}

const tileW, tileH = 220, 330

// Grid lays posters out in rows of the given width.
func Grid(tiles []Tile, perRow int) ([]byte, error) {
	rows := (len(tiles) + perRow - 1) / perRow
	dc := gg.NewContext(tileW*perRow, tileH*max(rows, 1))
	dc.SetRGB255(20, 24, 28)
	dc.Clear()
	canvas := dc.Image().(*image.RGBA)
	title, small := face(bold, 20), face(bold, 18)
	for i, t := range tiles {
		x, y := i%perRow*tileW, i/perRow*tileH
		if t.Poster != nil {
			draw.ApproxBiLinear.Scale(canvas, image.Rect(x, y, x+tileW, y+tileH), t.Poster, t.Poster.Bounds(), draw.Src, nil)
		} else {
			dc.SetRGB255(44, 52, 64)
			dc.DrawRectangle(float64(x+2), float64(y+2), tileW-4, tileH-4)
			dc.Fill()
			dc.SetFontFace(title)
			dc.SetRGB(1, 1, 1)
			lines := dc.WordWrap(t.Title, tileW-30)
			if len(lines) > 8 {
				lines = lines[:8]
			}
			for j, l := range lines {
				dc.DrawStringAnchored(fit(dc, l, tileW-20), float64(x)+tileW/2, float64(y)+tileH/2+(float64(j)-float64(len(lines)-1)/2)*26, 0.5, 0.5)
			}
		}
		if t.Rating > 0 {
			bx, by := float64(x+tileW-66), float64(y+tileH-38)
			dc.SetRGBA(0, 0, 0, 0.75)
			dc.DrawRoundedRectangle(bx, by, 58, 30, 6)
			dc.Fill()
			dc.SetRGB255(0, 224, 84)
			star(dc, bx+16, by+15, 9)
			dc.SetFontFace(small)
			dc.SetRGB(1, 1, 1)
			dc.DrawStringAnchored(fmt.Sprintf("%.1f", t.Rating), bx+40, by+14, 0.5, 0.5)
		}
	}
	return encode(dc)
}

// The Go fonts have no star, so draw one.
func star(dc *gg.Context, cx, cy, r float64) {
	for i := 0; i < 10; i++ {
		rad := r
		if i%2 == 1 {
			rad = r * 0.42
		}
		a := float64(i)*math.Pi/5 - math.Pi/2
		dc.LineTo(cx+rad*math.Cos(a), cy+rad*math.Sin(a))
	}
	dc.ClosePath()
	dc.Fill()
}
