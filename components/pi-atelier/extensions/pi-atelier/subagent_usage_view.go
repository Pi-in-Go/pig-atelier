package piatelier

import (
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/MichaelKinsy/PiG/extensions/sdk"
	"github.com/MichaelKinsy/PiG/extensions/sdk/tui"
)

const pointCostDecimals = 6

type chartRGB [3]int

var (
	subagentSeriesColors = []chartRGB{
		{244, 114, 182}, // chartPink
		{74, 222, 128},  // chartGreen
		{234, 200, 110}, // chartGold
		{177, 140, 255}, // accent
		{110, 168, 254}, // input
		{125, 211, 252}, // cache
	}

	chartRoundedGlyphs = []string{
		" ", "│", "─", "╰", "│", "│", "╭", "├",
		"─", "╯", "─", "┴", "╮", "┤", "┬", "┼",
	}
	chartBitCount = []int{0, 1, 1, 2, 1, 2, 2, 3, 1, 2, 2, 3, 2, 3, 3, 4}
)

const (
	edgeUp    = 1
	edgeRight = 2
	edgeDown  = 4
	edgeLeft  = 8
)

// SubagentUsageOverlay implements an interactive cost-curve and run inspector overlay
// matching upstream src/subagent-usage-view.ts and src/subagent-cost-chart.ts.
type SubagentUsageOverlay struct {
	rt             *Runtime
	ctx            sdk.Context
	snapshot       SubagentUsageSnapshot
	hasSnapshot    bool
	decimals       int
	focused        int // -1 means all series
	pointIndex     int // -1 means latest point of focused series
	legendPage     int
	legendPageSize int
	invalidate     func()
}

// NewSubagentUsageOverlay creates an interactive Subagent Usage overlay.
func NewSubagentUsageOverlay(rt *Runtime, ctx sdk.Context) *SubagentUsageOverlay {
	decimals := 3
	if rt != nil {
		snap := rt.Snapshot()
		if snap.Config.CurrencyDecimals >= 0 {
			decimals = snap.Config.CurrencyDecimals
		}
	}
	return &SubagentUsageOverlay{
		rt:             rt,
		ctx:            ctx,
		snapshot:       EmptySubagentUsage(),
		decimals:       decimals,
		focused:        -1,
		pointIndex:     -1,
		legendPage:     0,
		legendPageSize: 1,
	}
}

// SetSnapshot installs a SubagentUsageSnapshot to display in the overlay.
func (v *SubagentUsageOverlay) SetSnapshot(snap SubagentUsageSnapshot) {
	v.snapshot = snap
	v.hasSnapshot = true
	plottable := v.plottableSeries()
	if v.focused >= len(plottable) {
		v.focused = -1
		v.pointIndex = -1
	}
	if v.invalidate != nil {
		v.invalidate()
	}
}

// SetDecimals sets the display decimal precision for axis and summary costs.
func (v *SubagentUsageOverlay) SetDecimals(decimals int) {
	if decimals < 0 {
		decimals = 0
	}
	if decimals > 6 {
		decimals = 6
	}
	v.decimals = decimals
}

// SetInvalidate registers the repaint callback for sdk.RemoteComponent.
func (v *SubagentUsageOverlay) SetInvalidate(fn func()) {
	v.invalidate = fn
}

func (v *SubagentUsageOverlay) plottableSeries() []SubagentCostSeries {
	var out []SubagentCostSeries
	for _, s := range v.snapshot.CostHistory {
		if len(s.Points) > 1 {
			out = append(out, s)
		}
	}
	return out
}

func (v *SubagentUsageOverlay) totalCost() (float64, int) {
	total := 0.0
	priced := 0
	for _, r := range v.snapshot.Runs {
		if r.Priced {
			total += r.Cost
			priced++
		}
	}
	if priced == 0 && len(v.snapshot.CostHistory) > 0 {
		for _, s := range v.snapshot.CostHistory {
			if len(s.Points) > 0 {
				total += s.Points[len(s.Points)-1].Cost
			}
		}
	}
	return total, priced
}

// Render draws the rounded-border Subagent Usage overlay at the given width.
func (v *SubagentUsageOverlay) Render(width int) []string {
	if width < 6 {
		return nil
	}
	if width > 96 {
		width = 96
	}
	if width < 28 {
		return []string{TruncateRunes("Resize to view usage", width)}
	}

	st := newWSStyle(os.Getenv("NO_COLOR") == "")
	innerW := width - 2
	contentW := innerW - 2

	framed := func(text string) string {
		return st.border("│") + " " + fitVis(truncateVis(text, contentW, "…"), contentW) + " " + st.border("│")
	}

	title := " Subagent Usage "
	titleW := visWidth(title)
	rem := max(0, innerW-1-titleW)
	topBorder := truncateVis(st.border("╭─")+st.accentBold(title)+st.border(strings.Repeat("─", rem)+"╮"), width, "")

	var body []string

	// Summary bar: total cost, run count, pending/unavailable/partial counts.
	totalCost, _ := v.totalCost()
	runCount := len(v.snapshot.Runs)
	if runCount == 0 {
		runCount = len(v.snapshot.CostHistory)
	}
	partialCurves := 0
	for _, s := range v.snapshot.CostHistory {
		if s.Partial {
			partialCurves++
		}
	}
	summaryParts := []string{
		fmt.Sprintf("Total $%.*f", v.decimals, totalCost),
		fmt.Sprintf("%d run%s", runCount, pluralSuffix(runCount)),
	}
	if v.snapshot.Pending > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d pending", v.snapshot.Pending))
	}
	if v.snapshot.Unavailable > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d unavailable", v.snapshot.Unavailable))
	}
	if partialCurves > 0 || v.snapshot.HistoryUnavailable > 0 || v.snapshot.Limited {
		partialCount := partialCurves + v.snapshot.HistoryUnavailable
		if partialCount > 0 {
			summaryParts = append(summaryParts, fmt.Sprintf("%d partial", partialCount))
		} else {
			summaryParts = append(summaryParts, "partial")
		}
	}
	body = append(body, st.primary(strings.Join(summaryParts, " · ")))

	series := v.plottableSeries()
	legendCols := costLegendColumns(contentW)
	legendRows := 4
	v.legendPageSize = max(1, legendCols*legendRows)
	pageCount := max(1, (len(series)+v.legendPageSize-1)/v.legendPageSize)
	if v.focused >= 0 && v.focused < len(series) {
		v.legendPage = v.focused / v.legendPageSize
	} else if v.legendPage >= pageCount {
		v.legendPage = pageCount - 1
	}
	if v.legendPage < 0 {
		v.legendPage = 0
	}

	var activeSeries *SubagentCostSeries
	activePointIdx := -1
	if v.focused >= 0 && v.focused < len(series) {
		s := series[v.focused]
		activeSeries = &s
		lastPt := len(s.Points) - 1
		if v.pointIndex < 0 {
			activePointIdx = lastPt
		} else {
			activePointIdx = clampInt(v.pointIndex, 1, lastPt)
		}
	}

	focusedID := ""
	if activeSeries != nil {
		focusedID = activeSeries.ID
	}

	chartHeight := 8
	if contentW < 50 {
		chartHeight = 5
	}
	chartLines := renderSubagentCostChart(v.snapshot, contentW, v.decimals, true, st, subagentChartOptions{
		height:        chartHeight,
		focusedSeries: focusedID,
		focusedPoint:  activePointIdx,
		legendRows:    legendRows,
		legendPage:    v.legendPage,
	})
	if len(chartLines) == 0 {
		body = append(body, st.dim("No subagent cost history yet."))
	} else {
		body = append(body, chartLines...)
	}

	// Interactive point / run inspector readout.
	if activeSeries != nil && activePointIdx >= 0 && activePointIdx < len(activeSeries.Points) {
		pt := activeSeries.Points[activePointIdx]
		prevCost := 0.0
		if activePointIdx > 0 {
			prevCost = activeSeries.Points[activePointIdx-1].Cost
		}
		seriesNum := 0
		for i, s := range v.snapshot.CostHistory {
			if s.ID == activeSeries.ID {
				seriesNum = i + 1
				break
			}
		}
		elapsedSec := float64(pt.At-activeSeries.StartedAt) / 1000.0
		body = append(body,
			st.accent(fmt.Sprintf("#%d %s · Point %d/%d · %.1fs",
				seriesNum, SanitizeInline(activeSeries.Agent), activePointIdx, len(activeSeries.Points)-1, elapsedSec)),
			st.primary(fmt.Sprintf("Total $%.*f · +$%.*f",
				pointCostDecimals, pt.Cost, pointCostDecimals, pt.Cost-prevCost)),
		)
	} else {
		body = append(body, "", st.dim("Elapsed seconds · ↑/↓ select run · ←/→ inspect points"))
	}

	out := make([]string, 0, len(body)+5)
	out = append(out, topBorder)
	out = append(out, framed(""))
	for _, line := range body {
		out = append(out, framed(line))
	}
	out = append(out, framed(""))
	out = append(out, framed(st.dim("↑/↓ run · ←/→ point · [ ] point · A all · Esc close")))
	out = append(out, st.border("╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

// HandleInput processes keyboard input using Kitty-compatible key matching.
func (v *SubagentUsageOverlay) HandleInput(data string) (sdk.RemoteComponentResult, error) {
	if tui.IsKeyRelease(data) {
		return sdk.RemoteComponentResult{}, nil
	}
	if tui.MatchesKey(data, tui.Key.Escape) || tui.MatchesKey(data, tui.Key.Enter) || data == "q" || data == "Q" {
		return sdk.RemoteComponentResult{Done: true}, nil
	}

	series := v.plottableSeries()
	if len(series) == 0 {
		return sdk.RemoteComponentResult{}, nil
	}

	switch {
	case tui.MatchesKey(data, tui.Key.Up) || data == "k":
		v.pointIndex = -1
		if v.focused < 0 {
			v.focused = len(series) - 1
		} else {
			v.focused = (v.focused - 1 + len(series)) % len(series)
		}
	case tui.MatchesKey(data, tui.Key.Down) || data == "j":
		v.pointIndex = -1
		if v.focused < 0 {
			v.focused = 0
		} else {
			v.focused = (v.focused + 1) % len(series)
		}
	case tui.MatchesKey(data, tui.Key.Left) || data == "[":
		if v.focused < 0 {
			v.focused = 0
			v.pointIndex = -1
		}
		last := len(series[v.focused].Points) - 1
		cur := v.pointIndex
		if cur < 0 {
			cur = last
		}
		v.pointIndex = clampInt(cur-1, 1, last)
	case tui.MatchesKey(data, tui.Key.Right) || data == "]":
		if v.focused < 0 {
			v.focused = 0
			v.pointIndex = -1
		}
		last := len(series[v.focused].Points) - 1
		cur := v.pointIndex
		if cur < 0 {
			cur = last
		}
		v.pointIndex = clampInt(cur+1, 1, last)
	case data == "a" || data == "A":
		v.focused = -1
		v.pointIndex = -1
	case tui.MatchesKey(data, tui.Key.PageUp):
		v.focused = -1
		v.pointIndex = -1
		if v.legendPage > 0 {
			v.legendPage--
		}
	case tui.MatchesKey(data, tui.Key.PageDown):
		v.focused = -1
		v.pointIndex = -1
		maxPage := max(0, (len(series)+max(1, v.legendPageSize)-1)/max(1, v.legendPageSize)-1)
		if v.legendPage < maxPage {
			v.legendPage++
		}
	}
	if v.invalidate != nil {
		v.invalidate()
	}
	return sdk.RemoteComponentResult{}, nil
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

type subagentChartOptions struct {
	height        int
	focusedSeries string
	focusedPoint  int
	legendRows    int
	legendPage    int
}

func costLegendColumns(width int) int {
	if width >= 72 {
		return 3
	}
	if width >= 36 {
		return 2
	}
	return 1
}

func additionalSeriesRGB(index int) chartRGB {
	hue := math.Mod(float64(index-len(subagentSeriesColors))*137.508+52, 360)
	if hue < 0 {
		hue += 360
	}
	const saturation = 0.72
	lightness := 0.6
	if index%2 == 1 {
		lightness = 0.76
	}
	chroma := (1 - math.Abs(2*lightness-1)) * saturation
	x := chroma * (1 - math.Abs(math.Mod(hue/60, 2)-1))
	var r, g, b float64
	switch {
	case hue < 60:
		r, g, b = chroma, x, 0
	case hue < 120:
		r, g, b = x, chroma, 0
	case hue < 180:
		r, g, b = 0, chroma, x
	case hue < 240:
		r, g, b = 0, x, chroma
	case hue < 300:
		r, g, b = x, 0, chroma
	default:
		r, g, b = chroma, 0, x
	}
	toByte := func(c float64) int {
		v := int(math.Round((c + lightness - chroma/2) * 255))
		return clampInt(v, 0, 255)
	}
	return chartRGB{toByte(r), toByte(g), toByte(b)}
}

func seriesColor(index int) chartRGB {
	if index >= 0 && index < len(subagentSeriesColors) {
		return subagentSeriesColors[index]
	}
	return additionalSeriesRGB(index)
}

func paintRGB(st wsStyle, rgb chartRGB, text string) string {
	return st.wrap(fmt.Sprintf("38;2;%d;%d;%d", rgb[0], rgb[1], rgb[2]), text)
}

type chartUnitPoint struct {
	u float64
	v float64
}

type chartCurve struct {
	series SubagentCostSeries
	index  int
	points []chartUnitPoint
}

type curveXY struct {
	x float64
	y float64
}

type plotCell struct {
	occupied bool
	marker   bool
	index    int
	owner    int
	bits     int
}

func interpolateCostCurve(points []curveXY) []curveXY {
	if len(points) < 2 {
		return points
	}
	slopes := make([]float64, len(points)-1)
	for i := 1; i < len(points); i++ {
		before := points[i-1]
		after := points[i]
		if after.x > before.x {
			slopes[i-1] = (after.y - before.y) / (after.x - before.x)
		}
	}
	tangents := make([]float64, len(points))
	for i := range points {
		switch {
		case i == 0:
			tangents[i] = slopes[0]
		case i == len(points)-1:
			tangents[i] = slopes[len(slopes)-1]
		default:
			left := slopes[i-1]
			right := slopes[i]
			if left*right > 0 {
				tangents[i] = (2 * left * right) / (left + right)
			}
		}
	}
	var result []curveXY
	for i := 1; i < len(points); i++ {
		before := points[i-1]
		after := points[i]
		span := after.x - before.x
		steps := max(1, int(math.Ceil(math.Max(span, math.Abs(after.y-before.y))*2)))
		minY := math.Min(before.y, after.y)
		maxY := math.Max(before.y, after.y)
		for step := 0; step <= steps; step++ {
			t := float64(step) / float64(steps)
			t2 := t * t
			t3 := t2 * t
			y := (2*t3-3*t2+1)*before.y +
				(t3-2*t2+t)*span*tangents[i-1] +
				(-2*t3+3*t2)*after.y +
				(t3-t2)*span*tangents[i]
			if y < minY {
				y = minY
			}
			if y > maxY {
				y = maxY
			}
			result = append(result, curveXY{
				x: before.x + t*span,
				y: y,
			})
		}
	}
	return result
}

func chartGlyph(mask int, unicode bool) string {
	if unicode {
		if mask >= 0 && mask < len(chartRoundedGlyphs) {
			return chartRoundedGlyphs[mask]
		}
		return "─"
	}
	if mask == (edgeLeft|edgeRight) || mask == edgeLeft || mask == edgeRight {
		return "-"
	}
	if mask == edgeUp || mask == edgeDown || mask == (edgeUp|edgeDown) {
		return "|"
	}
	return "+"
}

func renderTextPlot(curves []chartCurve, columns, height int, opts subagentChartOptions) [][]plotCell {
	toCell := func(p chartUnitPoint) curveXY {
		return curveXY{
			x: p.u * float64(columns-1),
			y: float64(height-1) - p.v*float64(height-1),
		}
	}

	layers := make([][][]int, len(curves))
	for ci, curve := range curves {
		layer := make([][]int, height)
		for y := range height {
			layer[y] = make([]int, columns)
		}
		mark := func(x, y, dir int) {
			if y >= 0 && y < height && x >= 0 && x < columns {
				layer[y][x] |= dir
			}
		}
		mapped := make([]curveXY, len(curve.points))
		for i, p := range curve.points {
			mapped[i] = toCell(p)
		}
		interp := interpolateCostCurve(mapped)
		hasPrev := false
		prevX, prevY := 0, 0
		for _, pt := range interp {
			x := int(math.Round(pt.x))
			y := int(math.Round(pt.y))
			if !hasPrev {
				prevX, prevY = x, y
				hasPrev = true
				continue
			}
			for prevX < x {
				mark(prevX, prevY, edgeRight)
				prevX++
				mark(prevX, prevY, edgeLeft)
			}
			for prevY != y {
				upward := y < prevY
				if upward {
					mark(prevX, prevY, edgeUp)
					prevY--
					mark(prevX, prevY, edgeDown)
				} else {
					mark(prevX, prevY, edgeDown)
					prevY++
					mark(prevX, prevY, edgeUp)
				}
			}
		}
		layers[ci] = layer
	}

	hasMarker := false
	markerX, markerY, markerIndex := 0, 0, 0
	if opts.focusedSeries != "" && opts.focusedPoint >= 0 {
		for _, curve := range curves {
			if curve.series.ID == opts.focusedSeries && opts.focusedPoint < len(curve.points) {
				c := toCell(curve.points[opts.focusedPoint])
				markerX = int(math.Round(c.x))
				markerY = int(math.Round(c.y))
				markerIndex = curve.index
				hasMarker = true
				break
			}
		}
	}

	grid := make([][]plotCell, height)
	for y := range height {
		row := make([]plotCell, columns)
		for x := range columns {
			if hasMarker && markerX == x && markerY == y {
				row[x] = plotCell{occupied: true, marker: true, index: markerIndex}
				continue
			}
			var chosen plotCell
			weight := 0
			for owner, layer := range layers {
				bits := layer[y][x]
				if bits <= 0 || bits >= len(chartBitCount) {
					continue
				}
				count := chartBitCount[bits]
				priority := count
				if curves[owner].series.ID == opts.focusedSeries {
					priority += 10
				}
				if priority >= weight {
					chosen = plotCell{occupied: true, marker: false, owner: owner, bits: bits}
					weight = priority
				}
			}
			row[x] = chosen
		}
		grid[y] = row
	}
	return grid
}

func renderSubagentCostChart(
	usage SubagentUsageSnapshot,
	width int,
	decimals int,
	unicode bool,
	st wsStyle,
	opts subagentChartOptions,
) []string {
	if width < 24 {
		return nil
	}
	type indexedSeries struct {
		series SubagentCostSeries
		index  int
	}
	var selected []indexedSeries
	for i, s := range usage.CostHistory {
		if len(s.Points) > 1 {
			selected = append(selected, indexedSeries{series: s, index: i})
		}
	}
	incomplete := usage.Unavailable > 0 || usage.Limited || usage.HistoryUnavailable > 0
	if len(selected) == 0 {
		if incomplete {
			return []string{st.warn("Cost history unavailable · partial")}
		}
		if usage.Pending > 0 {
			return []string{st.dim("Cost curves · awaiting usage")}
		}
		if len(usage.Runs) > 0 {
			return []string{st.dim("Cost history unavailable")}
		}
		return nil
	}

	maximum := 0.0
	duration := int64(1)
	partial := incomplete
	for _, item := range selected {
		if item.series.Partial {
			partial = true
		}
		for _, pt := range item.series.Points {
			if pt.Cost > maximum {
				maximum = pt.Cost
			}
		}
		lastAt := item.series.Points[len(item.series.Points)-1].At
		if span := lastAt - item.series.StartedAt; span > duration {
			duration = span
		}
	}

	label := fmt.Sprintf("$%.*f", decimals, maximum)
	columns := width - len(label) - 2
	if columns < 10 {
		return nil
	}
	height := clampInt(opts.height, 3, 24)

	curves := make([]chartCurve, len(selected))
	for i, item := range selected {
		pts := make([]chartUnitPoint, len(item.series.Points))
		for j, pt := range item.series.Points {
			v := 0.0
			if maximum > 0 {
				v = pt.Cost / maximum
			}
			pts[j] = chartUnitPoint{
				u: float64(pt.At-item.series.StartedAt) / float64(duration),
				v: v,
			}
		}
		curves[i] = chartCurve{
			series: item.series,
			index:  item.index,
			points: pts,
		}
	}

	isDimmed := func(id string) bool {
		return opts.focusedSeries != "" && opts.focusedSeries != id
	}
	paintFocused := func(index int, id, text string) string {
		if isDimmed(id) {
			return st.dim(text)
		}
		return paintRGB(st, seriesColor(index), text)
	}
	axisLabel := func(y int) string {
		raw := ""
		if y == 0 {
			raw = label
		} else if y == height-1 {
			raw = "$0"
		}
		if len(raw) < len(label) {
			return strings.Repeat(" ", len(label)-len(raw)) + raw
		}
		return raw
	}

	header := fmt.Sprintf("Cost per agent · %d curve%s", len(selected), pluralSuffix(len(selected)))
	if partial {
		header += " · partial"
	}
	rows := []string{st.muted(header)}

	axisBar := "|"
	if unicode {
		axisBar = "│"
	}
	grid := renderTextPlot(curves, columns, height, opts)
	for y, line := range grid {
		var sb strings.Builder
		for _, cell := range line {
			if !cell.occupied {
				sb.WriteByte(' ')
				continue
			}
			if cell.marker {
				mk := "o"
				if unicode {
					mk = "●"
				}
				sb.WriteString(paintRGB(st, seriesColor(cell.index), mk))
				continue
			}
			curve := curves[cell.owner]
			sb.WriteString(paintFocused(curve.index, curve.series.ID, chartGlyph(cell.bits, unicode)))
		}
		rows = append(rows, st.dim(axisLabel(y)+" "+axisBar)+sb.String())
	}

	endLabel := fmt.Sprintf("%.0fs", float64(duration)/1000.0)
	if duration < 10_000 {
		endLabel = fmt.Sprintf("%.1fs", float64(duration)/1000.0)
	}
	gap := max(1, columns-len(endLabel)-2)
	rows = append(rows, st.dim(strings.Repeat(" ", len(label)+2)+"0s"+strings.Repeat(" ", gap)+endLabel))

	// Legend
	legendCols := costLegendColumns(width)
	legendRows := max(1, opts.legendRows)
	pageSize := legendCols * legendRows
	maxPage := max(0, (len(selected)+pageSize-1)/pageSize-1)
	page := clampInt(opts.legendPage, 0, maxPage)
	start := page * pageSize
	end := min(len(selected), start+pageSize)
	cellWidth := max(4, (width-(legendCols-1)*2)/legendCols)

	swatch := "-"
	if unicode {
		swatch = "━"
	}
	legendCells := make([]string, 0, end-start)
	for _, item := range selected[start:end] {
		name := truncateVis(SanitizeInline(fmt.Sprintf("#%d %s", item.index+1, item.series.Agent)), max(1, cellWidth-2), "…")
		text := swatch + " " + name
		pad := max(0, cellWidth-visWidth(text))
		legendCells = append(legendCells, paintFocused(item.index, item.series.ID, text)+strings.Repeat(" ", pad))
	}
	for i := 0; i < len(legendCells); i += legendCols {
		hi := min(len(legendCells), i+legendCols)
		rows = append(rows, strings.Join(legendCells[i:hi], "  "))
	}
	if len(selected) > pageSize {
		rows = append(rows, st.dim(fmt.Sprintf("Legend %d–%d/%d", start+1, end, len(selected))))
	}
	if len(usage.CostHistory) > len(selected) {
		rows = append(rows, st.dim(fmt.Sprintf("%d awaiting cost history", len(usage.CostHistory)-len(selected))))
	}
	return rows
}
