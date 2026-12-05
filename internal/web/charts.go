package web

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"github.com/Luckystrike561/teampulse/internal/insight"
)

const (
	chartWidth      = 640.0
	chartHeight     = 200.0
	chartPadLeft    = 44.0
	chartPadRight   = 8.0
	chartPadTop     = 10.0
	chartPadBottom  = 24.0
	chartPlotBottom = chartHeight - chartPadBottom
	chartPlotHeight = chartPlotBottom - chartPadTop
	chartPlotWidth  = chartWidth - chartPadLeft - chartPadRight
	chartLabelY     = chartHeight - 6
	tickLabelGap    = 6.0
	// chartTargetTicks is about how many gridlines a scale aims for.
	chartTargetTicks = 4
	// chartMaxLabels caps the labels under a chart so they do not overlap.
	chartMaxLabels = 6
	// columnGapShare is the part of each column's slot left empty.
	columnGapShare = 0.3
	pointRadius    = 3.5
	pointHitRadius = 10.0

	heatCellSize    = 18.0
	heatCellStep    = 21.0
	heatLabelWidth  = 36.0
	heatLabelHeight = 18.0
	heatHourEvery   = 6
	heatMinOpacity  = 0.18

	sparklineWidth  = 300.0
	sparklineHeight = 40.0
	sparklinePad    = 3.0

	// cycleTrendBucketDays makes the cycle time trend weekly: a daily
	// median over a merge or two is noise.
	cycleTrendBucketDays = 7
)

var (
	chartViewBox     = viewBoxOf(chartWidth, chartHeight)
	sparklineViewBox = viewBoxOf(sparklineWidth, sparklineHeight)

	openedSeries         = chartSeries{Label: "Opened", Class: "series-opened"}
	mergedSeries         = chartSeries{Label: "Merged", Class: "series-merged"}
	throughputSeries     = []chartSeries{openedSeries, mergedSeries}
	personActivitySeries = []chartSeries{
		openedSeries, mergedSeries, {Label: "Reviews given", Class: "series-reviews"},
	}
	openAgeSeries = []chartSeries{{Label: "Open pull requests", Class: "series-open"}}

	durationSteps = []time.Duration{
		15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour,
		12 * time.Hour, 24 * time.Hour, 48 * time.Hour, 72 * time.Hour, 7 * 24 * time.Hour,
		14 * 24 * time.Hour, 30 * 24 * time.Hour, 60 * 24 * time.Hour, 90 * 24 * time.Hour,
	}
)

type chartSeries struct {
	Label string
	Class string
}

type chartTick struct {
	Y     string
	Label string
}

type chartLabel struct {
	X    string
	Y    string
	Text string
}

// chartAxes are a chart's gridlines, one per tick of its scale, and the
// labels under its columns.
type chartAxes struct {
	Ticks  []chartTick
	Labels []chartLabel
}

type chartBar struct {
	X      string
	Y      string
	Width  string
	Height string
	Class  string
}

// chartColumn is one slot of a column chart. X and Width span the whole
// slot, so hovering anywhere over it shows its title.
type chartColumn struct {
	Title string
	X     string
	Width string
	Bars  []chartBar
}

type columnChart struct {
	Columns []chartColumn
	Axes    chartAxes
	IsEmpty bool
}

// chartSlot is a column to draw: one value per series.
type chartSlot struct {
	Label  string
	Title  string
	Values []int
}

type chartPoint struct {
	X     string
	Y     string
	Title string
}

type lineChart struct {
	Path    string
	Points  []chartPoint
	Axes    chartAxes
	IsEmpty bool
}

type heatmapCell struct {
	X       string
	Y       string
	Opacity string
	Title   string
	IsEmpty bool
}

type heatmapChart struct {
	ViewBox  string
	Cells    []heatmapCell
	Weekdays []chartLabel
	Hours    []chartLabel
	IsEmpty  bool
}

type sparkline struct {
	Line    string
	Area    string
	Title   string
	IsEmpty bool
}

// meterRow is a labelled horizontal bar, Width a share of the longest.
type meterRow struct {
	Label string
	Value string
	Width templ.SafeCSS
	Class string
}

func px(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func viewBoxOf(width, height float64) string {
	return "0 0 " + px(width) + " " + px(height)
}

func percentWidth(part, whole int) templ.SafeCSS {
	return templ.SafeCSS(fmt.Sprintf("width:%.1f%%", float64(part)*100/float64(whole)))
}

func chartYOf(value, top float64) float64 {
	return chartPlotBottom - value/top*chartPlotHeight
}

// countScale picks the top of a scale reaching highest and the step
// between its ticks, a step of 1, 2 or 5 times a power of ten.
func countScale(highest int) (int, int) {
	for magnitude := 1; ; magnitude *= 10 {
		for _, factor := range []int{1, 2, 5} {
			step := factor * magnitude
			if step*chartTargetTicks >= highest {
				return (highest + step - 1) / step * step, step
			}
		}
	}
}

// durationScale is countScale for durations, stepping by round spans of
// time so tick labels read well.
func durationScale(highest time.Duration) (time.Duration, time.Duration) {
	step := durationSteps[len(durationSteps)-1]

	for _, candidate := range durationSteps {
		if candidate*chartTargetTicks >= highest {
			step = candidate

			break
		}
	}

	top := highest.Truncate(step)
	if top < highest {
		top += step
	}

	return top, step
}

func ticksOf(top, step float64, format func(float64) string) []chartTick {
	count := int(math.Round(top / step))

	ticks := make([]chartTick, 0, count+1)
	for i := range count + 1 {
		value := float64(i) * step
		ticks = append(ticks, chartTick{Y: px(chartYOf(value, top)), Label: format(value)})
	}

	return ticks
}

func slotWidthOf(slots int) float64 {
	return chartPlotWidth / float64(slots)
}

func slotCenterOf(i, slots int) float64 {
	return chartPadLeft + (float64(i)+0.5)*slotWidthOf(slots)
}

// labelsOf labels evenly spread slots, at most chartMaxLabels of them.
func labelsOf(texts []string) []chartLabel {
	every := (len(texts) + chartMaxLabels - 1) / chartMaxLabels

	labels := make([]chartLabel, 0, chartMaxLabels)
	for i := 0; i < len(texts); i += every {
		labels = append(labels, chartLabel{X: px(slotCenterOf(i, len(texts))), Y: px(chartLabelY), Text: texts[i]})
	}

	return labels
}

func newColumnChart(series []chartSeries, slots []chartSlot) columnChart {
	highest := 0
	for _, slot := range slots {
		highest = max(highest, slices.Max(slot.Values))
	}

	if highest == 0 {
		return columnChart{IsEmpty: true}
	}

	top, step := countScale(highest)
	chart := columnChart{Columns: make([]chartColumn, 0, len(slots))}
	chart.Axes.Ticks = ticksOf(float64(top), float64(step), func(v float64) string {
		return strconv.Itoa(int(v))
	})

	slotWidth := slotWidthOf(len(slots))
	barWidth := slotWidth * (1 - columnGapShare) / float64(len(series))
	texts := make([]string, 0, len(slots))

	for i, slot := range slots {
		left := chartPadLeft + float64(i)*slotWidth
		column := chartColumn{Title: slot.Title, X: px(left), Width: px(slotWidth)}

		for j, value := range slot.Values {
			if value == 0 {
				continue
			}

			y := chartYOf(float64(value), float64(top))
			column.Bars = append(column.Bars, chartBar{
				X:      px(left + slotWidth*columnGapShare/2 + float64(j)*barWidth),
				Y:      px(y),
				Width:  px(barWidth),
				Height: px(chartPlotBottom - y),
				Class:  series[j].Class,
			})
		}

		chart.Columns = append(chart.Columns, column)
		texts = append(texts, slot.Label)
	}

	chart.Axes.Labels = labelsOf(texts)

	return chart
}

func bucketUnit(bucketDays int) string {
	if bucketDays == 1 {
		return "day"
	}

	return "week"
}

func bucketName(bucket insight.Bucket, bucketDays int) string {
	if bucketDays == 1 {
		return bucket.Start.Format("Mon, Jan 2")
	}

	return "Week of " + bucket.Start.Format("Jan 2")
}

func bucketTitle(bucket insight.Bucket, bucketDays int) string {
	return fmt.Sprintf("%s: %d opened, %d merged, %d closed unmerged, %s",
		bucketName(bucket, bucketDays), bucket.Opened, bucket.Merged, bucket.Closed,
		countNoun(bucket.Reviews, "review", "reviews"))
}

func throughputChart(buckets []insight.Bucket, bucketDays int) columnChart {
	slots := make([]chartSlot, 0, len(buckets))
	for _, bucket := range buckets {
		slots = append(slots, chartSlot{
			Label:  bucket.Start.Format("Jan 2"),
			Title:  bucketTitle(bucket, bucketDays),
			Values: []int{bucket.Opened, bucket.Merged},
		})
	}

	return newColumnChart(throughputSeries, slots)
}

func personActivityChart(buckets []insight.Bucket, bucketDays int) columnChart {
	slots := make([]chartSlot, 0, len(buckets))
	for _, bucket := range buckets {
		slots = append(slots, chartSlot{
			Label:  bucket.Start.Format("Jan 2"),
			Title:  bucketTitle(bucket, bucketDays),
			Values: []int{bucket.Opened, bucket.Merged, bucket.Reviews},
		})
	}

	return newColumnChart(personActivitySeries, slots)
}

func ageLabel(age insight.AgeBucket) string {
	switch {
	case age.Min == 0:
		return "<" + formatDuration(age.Max)
	case age.Max == 0:
		return formatDuration(age.Min) + "+"
	default:
		return formatDuration(age.Min) + "–" + formatDuration(age.Max)
	}
}

func openAgeChart(ages []insight.AgeBucket) columnChart {
	slots := make([]chartSlot, 0, len(ages))
	for _, age := range ages {
		slots = append(slots, chartSlot{
			Label:  ageLabel(age),
			Title:  countNoun(age.PullRequests, "pull request", "pull requests") + " opened " + ageLabel(age) + " ago",
			Values: []int{age.PullRequests},
		})
	}

	return newColumnChart(openAgeSeries, slots)
}

func formatTickDuration(v float64) string {
	if v == 0 {
		return "0"
	}

	return formatDuration(time.Duration(v))
}

func cycleTrendChart(buckets []insight.Bucket) lineChart {
	var highest time.Duration

	for _, bucket := range buckets {
		if bucket.MedianCycle.IsKnown {
			highest = max(highest, bucket.MedianCycle.Value)
		}
	}

	if highest <= 0 {
		return lineChart{IsEmpty: true}
	}

	top, step := durationScale(highest)
	chart := lineChart{Points: make([]chartPoint, 0, len(buckets))}
	chart.Axes.Ticks = ticksOf(float64(top), float64(step), formatTickDuration)

	var path strings.Builder

	isDrawing := false
	texts := make([]string, 0, len(buckets))

	for i, bucket := range buckets {
		texts = append(texts, bucket.Start.Format("Jan 2"))

		if !bucket.MedianCycle.IsKnown {
			isDrawing = false

			continue
		}

		x := px(slotCenterOf(i, len(buckets)))
		y := px(chartYOf(float64(bucket.MedianCycle.Value), float64(top)))

		command := "L"
		if !isDrawing {
			command = "M"
		}

		path.WriteString(command + x + " " + y + " ")

		isDrawing = true

		chart.Points = append(chart.Points, chartPoint{
			X: x,
			Y: y,
			Title: fmt.Sprintf("%s: median cycle %s over %s", bucketName(bucket, cycleTrendBucketDays),
				formatDuration(bucket.MedianCycle.Value), countNoun(bucket.Merged, "merge", "merges")),
		})
	}

	chart.Path = path.String()
	chart.Axes.Labels = labelsOf(texts)

	return chart
}

func heatmapChartOf(heatmap insight.Heatmap) heatmapChart {
	highest := 0
	for _, hours := range heatmap {
		highest = max(highest, slices.Max(hours[:]))
	}

	if highest == 0 {
		return heatmapChart{IsEmpty: true}
	}

	hourCount := len(heatmap[0])
	chart := heatmapChart{
		ViewBox: viewBoxOf(heatLabelWidth+float64(hourCount)*heatCellStep,
			float64(len(heatmap))*heatCellStep+heatLabelHeight),
		Cells: make([]heatmapCell, 0, len(heatmap)*hourCount),
	}

	for day, hours := range heatmap {
		weekday := time.Weekday((day + 1) % len(heatmap)).String()[:3]
		y := float64(day) * heatCellStep
		chart.Weekdays = append(chart.Weekdays, chartLabel{X: "0", Y: px(y + heatCellSize/2), Text: weekday})

		for hour, count := range hours {
			chart.Cells = append(chart.Cells, heatmapCell{
				X:       px(heatLabelWidth + float64(hour)*heatCellStep),
				Y:       px(y),
				Opacity: fmt.Sprintf("%.2f", heatMinOpacity+(1-heatMinOpacity)*float64(count)/float64(highest)),
				Title:   fmt.Sprintf("%s %02d:00 · %s", weekday, hour, countNoun(count, "action", "actions")),
				IsEmpty: count == 0,
			})
		}
	}

	for hour := 0; hour < hourCount; hour += heatHourEvery {
		chart.Hours = append(chart.Hours, chartLabel{
			X:    px(heatLabelWidth + float64(hour)*heatCellStep + heatCellSize/2),
			Y:    px(float64(len(heatmap))*heatCellStep + heatLabelHeight/2),
			Text: fmt.Sprintf("%02d", hour),
		})
	}

	return chart
}

func sparklineOf(buckets []insight.Bucket, bucketDays int) sparkline {
	if len(buckets) < 2 {
		return sparkline{IsEmpty: true}
	}

	highest, total := 0, 0
	for _, bucket := range buckets {
		highest = max(highest, bucket.Actions)
		total += bucket.Actions
	}

	step := sparklineWidth / float64(len(buckets)-1)
	scale := float64(max(highest, 1))

	var line strings.Builder

	for i, bucket := range buckets {
		command := "L"
		if i == 0 {
			command = "M"
		}

		y := sparklineHeight - sparklinePad - float64(bucket.Actions)/scale*(sparklineHeight-2*sparklinePad)
		line.WriteString(command + px(float64(i)*step) + " " + px(y) + " ")
	}

	bottom := px(sparklineHeight)

	return sparkline{
		Line: line.String(),
		Area: line.String() + "L" + px(sparklineWidth) + " " + bottom + " L0 " + bottom + " Z",
		Title: fmt.Sprintf("%s, at most %d in a %s", countNoun(total, "action", "actions"), highest,
			bucketUnit(bucketDays)),
	}
}

func blockerMeters(counts []insight.BlockerCount) []meterRow {
	highest := 0
	for _, count := range counts {
		highest = max(highest, count.PullRequests)
	}

	rows := make([]meterRow, 0, len(counts))
	for _, count := range counts {
		rows = append(rows, meterRow{
			Label: count.Kind.String(),
			Value: strconv.Itoa(count.PullRequests),
			Width: percentWidth(count.PullRequests, highest),
			Class: string(blockerTone(count.Kind)),
		})
	}

	return rows
}
