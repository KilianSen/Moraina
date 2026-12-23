package report

import (
	"fmt"
	"math"

	"diskvis/internal/scan"
)

// The HTML report's treemap is laid out here and written as static SVG:
// a squarified layout (Bruls, Huizing and van Wijk) of the same data the
// app's treemap draws. Doing it in Go rather than snapshotting the app's
// canvas keeps the report independent of the window (any size, no
// rendering round trip, works for a saved scan), sharp at any zoom and
// in print, and every name goes through the same escaping as the rest of
// the page. The cost is that it does not copy the canvas pixel for pixel.

// tmRect is one rectangle of the SVG treemap.
type tmRect struct {
	X, Y, W, H float64
	Fill       string
	// Title is the tooltip: the item's path and size.
	Title string
	// Label is drawn in a folder's header band, if there is room.
	Label  string
	LabelY float64
	Dir    bool
	// Leaf tiles are light: their label is dark.
	Leaf bool
}

const (
	tmWidth    = 1200.0
	tmHeight   = 640.0
	tmHeader   = 16.0  // a folder's label band
	tmMinArea  = 9.0   // smaller rectangles are not drawn
	tmMaxDepth = 8     // levels drawn below the root
	tmMaxRects = 4000  // bounds the size of the page
	tmMinLabel = 60.0  // narrowest folder that gets a label
	tmCharW    = 6.4   // average width of a label character, for cutting labels
	tmHueCount = 12    // hues, the same as the app's (frontend/src/lib/colors.ts)
	tmPad      = 1.0   // gap inside a folder's frame
	tmFrameMin = 900.0 // smallest folder area that gets a frame and band
)

var tmHues = [tmHueCount]int{212, 28, 152, 348, 268, 46, 188, 316, 96, 8, 236, 128}

// layoutTreemap lays out the treemap of root (whose path is rootPath) in
// a tmWidth × tmHeight box.
func layoutTreemap(root *scan.TMNode, rootPath string, u Units) []tmRect {
	if root == nil || root.V <= 0 {
		return nil
	}
	l := &tmLayout{u: u}
	// Breadth first, so that the rectangle budget is spent on every
	// branch's first levels before any branch's details (and parents
	// are drawn before, so below, their children).
	queue := []tmItem{{n: root, path: rootPath, x: 0, y: 0, w: tmWidth, h: tmHeight, hue: -1}}
	for len(queue) > 0 && !l.full() {
		it := queue[0]
		queue = queue[1:]
		queue = append(queue, l.node(it)...)
	}
	return l.rects
}

type tmLayout struct {
	u     Units
	rects []tmRect
}

// tmItem is a node waiting to be drawn in its box. hue is the index of
// its branch's color, -1 while no folder has split into branches yet.
type tmItem struct {
	n          *scan.TMNode
	path       string
	x, y, w, h float64
	depth, hue int
}

func (l *tmLayout) full() bool { return len(l.rects) >= tmMaxRects }

// node draws it and returns its children to draw next.
func (l *tmLayout) node(it tmItem) []tmItem {
	n, x, y, w, h, depth, hue := it.n, it.x, it.y, it.w, it.h, it.depth, it.hue
	if w*h < tmMinArea {
		return nil
	}
	title := fmt.Sprintf("%s — %s", EscapeControl(it.path), FormatSize(n.V, l.u))
	if len(n.C) == 0 || depth > tmMaxDepth {
		r := tmRect{X: x, Y: y, W: w, H: h, Fill: tmFill(hue, depth, n.Dir, n.Other > 0), Title: title, Dir: n.Dir, Leaf: true}
		if w >= tmMinLabel && h >= 22 {
			r.Label = cutLabel(EscapeControl(n.Name)+"  "+FormatSize(n.V, l.u), w-8)
			r.LabelY = y + 14
		}
		l.rects = append(l.rects, r)
		return nil
	}
	if depth > 0 {
		r := tmRect{X: x, Y: y, W: w, H: h, Fill: tmFrame(hue, depth), Title: title, Dir: true}
		if w*h >= tmFrameMin && h > tmHeader+8 {
			if w >= tmMinLabel {
				r.Label = cutLabel(EscapeControl(n.Name)+"  "+FormatSize(n.V, l.u), w-8)
				r.LabelY = y + 11.5
			}
			y += tmHeader
			h -= tmHeader
		}
		l.rects = append(l.rects, r)
		x, y, w, h = x+tmPad, y+tmPad, w-2*tmPad, h-2*tmPad
		if w <= 0 || h <= 0 {
			return nil
		}
	}
	vals := make([]float64, 0, len(n.C))
	kids := make([]*scan.TMNode, 0, len(n.C))
	for _, c := range n.C {
		if c.V > 0 {
			vals = append(vals, float64(c.V))
			kids = append(kids, c)
		}
	}
	// Colors split at the first folder that is not almost all one child,
	// as in the app: a folder holding one huge subfolder stays one color.
	split := hue < 0 && (len(kids) == 0 || float64(kids[0].V) < 0.9*float64(n.V))
	out := make([]tmItem, 0, len(kids))
	for i, box := range squarify(vals, x, y, w, h) {
		c := kids[i]
		childHue := hue
		if split {
			childHue = i % tmHueCount
		}
		childPath := joinPath(it.path, c.Name)
		if c.Other > 0 {
			childPath = joinPath(it.path, "("+c.Name+")")
		}
		out = append(out, tmItem{n: c, path: childPath, x: box[0], y: box[1], w: box[2], h: box[3], depth: depth + 1, hue: childHue})
	}
	return out
}

func joinPath(dir, name string) string {
	if dir == "" {
		return name
	}
	last := dir[len(dir)-1]
	if last == '/' || last == '\\' {
		return dir + name
	}
	sep := "/"
	for i := range len(dir) {
		if dir[i] == '\\' {
			sep = `\`
			break
		}
	}
	return dir + sep + name
}

// tmFill is the color of a leaf: its branch's hue, folders darker than
// files, merged small items gray.
func tmFill(hue, depth int, dir, other bool) string {
	switch {
	case other:
		return "hsl(220 6% 70%)"
	case hue < 0:
		return "hsl(220 6% 62%)"
	}
	light := 62 + min(depth, 6)*3
	if dir {
		light -= 8
	}
	return fmt.Sprintf("hsl(%d 58%% %d%%)", tmHues[hue], light)
}

// tmFrame is the color of a folder's frame and label band.
func tmFrame(hue, depth int) string {
	if hue < 0 {
		return "hsl(220 6% 50%)"
	}
	return fmt.Sprintf("hsl(%d 42%% %d%%)", tmHues[hue], 40+min(depth, 6)*4)
}

// cutLabel shortens s to about width pixels.
func cutLabel(s string, width float64) string {
	maxChars := int(width / tmCharW)
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	if maxChars < 2 {
		return ""
	}
	return string(r[:maxChars-1]) + "…"
}

// squarify lays out values (largest first) in the box (x, y, w, h) so that
// the rectangles are as close to squares as it can. It returns one
// [x, y, w, h] per value.
func squarify(vals []float64, x, y, w, h float64) [][4]float64 {
	out := make([][4]float64, len(vals))
	var total float64
	for _, v := range vals {
		total += v
	}
	if total <= 0 || w <= 0 || h <= 0 {
		return out
	}
	scale := w * h / total
	areas := make([]float64, len(vals))
	for i, v := range vals {
		areas[i] = v * scale
	}
	worst := func(row []float64, side float64) float64 {
		var sum, hi float64
		lo := math.Inf(1)
		for _, a := range row {
			sum += a
			hi = max(hi, a)
			lo = min(lo, a)
		}
		if sum <= 0 || lo <= 0 {
			return math.Inf(1)
		}
		s2, sum2 := side*side, sum*sum
		return max(s2*hi/sum2, sum2/(s2*lo))
	}
	for i := 0; i < len(areas); {
		side := min(w, h)
		j := i + 1
		best := worst(areas[i:j], side)
		for j < len(areas) {
			next := worst(areas[i:j+1], side)
			if next > best {
				break
			}
			best = next
			j++
		}
		var rowSum float64
		for _, a := range areas[i:j] {
			rowSum += a
		}
		if w >= h {
			// A column along the left side.
			colW := rowSum / h
			yy := y
			for k := i; k < j; k++ {
				hh := areas[k] / colW
				out[k] = [4]float64{x, yy, colW, hh}
				yy += hh
			}
			x += colW
			w -= colW
		} else {
			// A row along the top.
			rowH := rowSum / w
			xx := x
			for k := i; k < j; k++ {
				ww := areas[k] / rowH
				out[k] = [4]float64{xx, y, ww, rowH}
				xx += ww
			}
			y += rowH
			h -= rowH
		}
		i = j
	}
	return out
}
