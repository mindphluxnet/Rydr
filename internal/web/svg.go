package web

import (
	"fmt"
	"html/template"
	"math"
	"strings"

	"rydr/internal/geo"
)

// routeSVG draws an activity's route as a small inline SVG (no map tiles needed).
func routeSVG(poly string, w, h int) template.HTML {
	pts := geo.SimplifyTo(geo.DecodePolyline(poly), 120)
	if len(pts) < 2 {
		return ""
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	k := math.Cos(pts[0].Lat * math.Pi / 180)
	xy := make([][2]float64, len(pts))
	for i, p := range pts {
		x, y := p.Lon*k, -p.Lat
		xy[i] = [2]float64{x, y}
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	pad := 4.0
	sx, sy := maxX-minX, maxY-minY
	scale := math.Min((float64(w)-2*pad)/math.Max(sx, 1e-9), (float64(h)-2*pad)/math.Max(sy, 1e-9))
	ox := (float64(w) - sx*scale) / 2
	oy := (float64(h) - sy*scale) / 2
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="route" viewBox="0 0 %d %d" width="%d" height="%d" aria-hidden="true"><polyline points="`, w, h, w, h)
	for i, p := range xy {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", ox+(p[0]-minX)*scale, oy+(p[1]-minY)*scale)
	}
	b.WriteString(`"/></svg>`)
	return template.HTML(b.String())
}
