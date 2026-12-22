package handlers

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"

	"zenvosoft.com/demand-forecasting-tool/internal/domain"
	"zenvosoft.com/demand-forecasting-tool/internal/platform/web"
)

// curve is one line of a chart. Months without a value are NaN.
type curve struct {
	name, class string
	values      []float64
}

const (
	chartWidth  = 960.0
	chartHeight = 300.0
	chartLeft   = 72.0
	chartRight  = 30.0
	chartTop    = 12.0
	chartBottom = 34.0
)

// step returns a round distance between grid lines, about five for the range.
func step(top float64) float64 {
	if top <= 0 {
		return 1
	}
	raw := top / 5
	unit := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, k := range []float64{1, 2, 5} {
		if raw <= k*unit {
			return k * unit
		}
	}
	return 10 * unit
}

// chart draws curves over months as SVG. low and high add a band and may be
// nil. All texts that come from users are escaped.
func chart(title string, months []domain.Month, curves []curve, low, high []float64) template.HTML {
	n := len(months)
	if n == 0 {
		return `<p class="empty">No data yet.</p>`
	}
	top := 0.0
	for _, list := range append([]curve{{values: high}}, curves...) {
		for _, v := range list.values {
			if !math.IsNaN(v) {
				top = max(top, v)
			}
		}
	}
	grid := step(top)
	top = max(grid, math.Ceil(top/grid)*grid)
	x := func(i int) float64 {
		if n == 1 {
			return chartLeft
		}
		return chartLeft + (chartWidth-chartLeft-chartRight)*float64(i)/float64(n-1)
	}
	y := func(v float64) float64 {
		return chartHeight - chartBottom - (chartHeight-chartTop-chartBottom)*v/top
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<figure class="chart"><svg viewBox="0 0 %g %g" role="img" aria-label="%s">`, chartWidth, chartHeight, html.EscapeString(title))
	for v := 0.0; v <= top*1.0001; v += grid {
		fmt.Fprintf(&b, `<line class="grid-line" x1="%g" x2="%g" y1="%.1f" y2="%.1f"/><text class="axis" x="%g" y="%.1f" text-anchor="end">%s</text>`,
			chartLeft, chartWidth-chartRight, y(v), y(v), chartLeft-8, y(v)+4, web.FormatFloat(math.Round(v*1000)/1000))
	}
	every := (n + 11) / 12
	for i := 0; i < n; i += every {
		fmt.Fprintf(&b, `<text class="axis" x="%.1f" y="%g" text-anchor="middle">%s</text>`, x(i), chartHeight-10, months[i].Text())
	}
	if low != nil {
		var up, down []string
		for i := range months {
			if !math.IsNaN(high[i]) {
				up = append(up, fmt.Sprintf("%.1f,%.1f", x(i), y(high[i])))
				down = append([]string{fmt.Sprintf("%.1f,%.1f", x(i), y(low[i]))}, down...)
			}
		}
		fmt.Fprintf(&b, `<polygon class="band" points="%s"/>`, strings.Join(append(up, down...), " "))
	}
	for _, c := range curves {
		drawCurve(&b, c, months, x, y)
	}
	b.WriteString(`</svg><figcaption>`)
	for _, c := range curves {
		fmt.Fprintf(&b, `<span class="key %s">%s</span>`, c.class, html.EscapeString(c.name))
	}
	if low != nil {
		b.WriteString(`<span class="key band">range for about 8 of 10 cases</span>`)
	}
	b.WriteString(`</figcaption></figure>`)
	return template.HTML(b.String())
}

// drawCurve draws a line that is interrupted where values are missing.
func drawCurve(b *strings.Builder, c curve, months []domain.Month, x func(int) float64, y func(float64) float64) {
	var part []string
	flush := func() {
		if len(part) > 1 {
			fmt.Fprintf(b, `<polyline class="curve %s" points="%s"/>`, c.class, strings.Join(part, " "))
		}
		part = nil
	}
	for i, v := range c.values {
		if math.IsNaN(v) {
			flush()
			continue
		}
		part = append(part, fmt.Sprintf("%.1f,%.1f", x(i), y(v)))
		fmt.Fprintf(b, `<circle class="dot %s" cx="%.1f" cy="%.1f" r="3"><title>%s, %s: %s</title></circle>`,
			c.class, x(i), y(v), html.EscapeString(c.name), months[i].Text(), web.FormatFloat(math.Round(v*100)/100))
	}
	flush()
}

// blank is a curve without values.
func blank(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

// historyChart draws the last four years of a series.
func historyChart(title string, points []domain.Point) template.HTML {
	points = points[max(0, len(points)-48):]
	months := make([]domain.Month, len(points))
	sold, clean := blank(len(points)), blank(len(points))
	differs := false
	for i, p := range points {
		months[i], sold[i], clean[i] = p.Month, p.Sold, p.Clean
		differs = differs || p.Sold != p.Clean
	}
	curves := []curve{{"Sales", "sold", sold}}
	if differs {
		curves = append([]curve{{"Used for the forecast", "clean", clean}}, curves...)
	}
	return chart(title, months, curves, nil, nil)
}

// lineChart draws three years of history and the forecast of one series.
func lineChart(v domain.LineView) template.HTML {
	points := v.Points[max(0, len(v.Points)-36):]
	n := len(points) + len(v.Cells)
	months := make([]domain.Month, 0, n)
	clean, base, final, sold, low, high := blank(n), blank(n), blank(n), blank(n), blank(n), blank(n)
	for i, p := range points {
		months = append(months, p.Month)
		clean[i] = p.Clean
	}
	known := false
	for j, c := range v.Cells {
		i := len(points) + j
		months = append(months, c.Month)
		base[i], final[i], low[i], high[i] = c.Base, c.Final, c.Low, c.High
		if c.Known {
			sold[i], known = c.Sold, true
		}
	}
	curves := []curve{{"Sales without special effects", "clean", clean}, {"Calculated", "base", base}, {"Forecast", "final", final}}
	if known {
		curves = append(curves, curve{"Sales since then", "sold", sold})
	}
	if !v.Tested() {
		low, high = nil, nil
	}
	return chart("History and forecast of "+v.Product.Label()+", "+v.Region.Name, months, curves, low, high)
}

// totalChart draws the months of a plan in money.
func totalChart(totals []domain.Total) template.HTML {
	months := make([]domain.Month, len(totals))
	value, before, sold := blank(len(totals)), blank(len(totals)), blank(len(totals))
	known := false
	for i, t := range totals {
		months[i], value[i], before[i] = t.Month, t.Value, t.Before
		if t.Known {
			sold[i], known = t.Sold, true
		}
	}
	curves := []curve{{"One year earlier", "clean", before}, {"Forecast", "final", value}}
	if known {
		curves = append(curves, curve{"Sales since then", "sold", sold})
	}
	return chart("Forecast in money by month", months, curves, nil, nil)
}
