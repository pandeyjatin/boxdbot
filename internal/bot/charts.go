package bot

import (
	"math"
	"strconv"
	"time"

	"boxdbot/internal/store"
)

// columns is a chart over time, drawn by the dashboard's template.
type columns struct {
	Title, Note  string
	Unit         string // "log" or "command"
	Head, Counts string // of the table
	Total        int
	Top, Middle  int // axis labels
	Columns      []column
}

type column struct {
	Label  string // in the tooltip and table
	Tick   string // under the axis, empty for most
	N      int
	Height float64 // percent
	Late   bool    // in the right half, so its tooltip opens to the left
}

// bars ranks things by one number.
type bars struct {
	Title, Note, Empty string
	Bars               []bar
}

type bar struct {
	Name  string
	N     int
	Width float64 // percent
}

// overTime makes a chart with a date under every nth column, counted from the last.
func overTime(c columns, counts []store.Count, every int, label func(time.Time) string) columns {
	most := 0
	for _, x := range counts {
		most = max(most, x.N)
	}
	c.Top = axisTop(most)
	c.Middle = c.Top / 2
	for i, x := range counts {
		k := column{Label: label(x.Day), N: x.N, Height: 100 * float64(x.N) / float64(c.Top), Late: i >= len(counts)/2}
		if (len(counts)-1-i)%every == 0 {
			k.Tick = x.Day.Format("2 Jan")
		}
		c.Total += x.N
		c.Columns = append(c.Columns, k)
	}
	return c
}

func ranked(b bars, counts []store.Count, name func(string) string) bars {
	for _, x := range counts {
		b.Bars = append(b.Bars, bar{name(x.Name), x.N, 100 * float64(x.N) / float64(counts[0].N)})
	}
	return b
}

// axisTop is the lowest round number that is at least n and has a round half.
func axisTop(n int) int {
	if n <= 2 {
		return 2
	}
	unit := int(math.Pow10(len(strconv.Itoa(n)) - 1))
	for _, m := range []int{1, 2, 4, 6, 8, 10} {
		if m*unit >= n && m*unit%2 == 0 {
			return m * unit
		}
	}
	return 10 * unit
}

func comma(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// count is plural with thousands separated.
func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return comma(n) + " " + word
}
