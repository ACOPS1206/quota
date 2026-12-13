package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func clampEnd(end, now time.Time, span time.Duration) time.Time {
	minEnd := now.Add(-7 * 24 * time.Hour).Add(span)
	if end.Before(minEnd) {
		end = minEnd
	}
	if !end.Before(now) {
		return time.Time{}
	}
	return end
}
func pan(end, now time.Time, span time.Duration, back bool) time.Time {
	if end.IsZero() {
		end = now
	}
	step := span / 4
	if back {
		step = -step
	}
	return clampEnd(end.Add(step), now, span)
}

type ExportPoint struct {
	Series    string    `json:"series"`
	At        time.Time `json:"at"`
	Used      float64   `json:"used_percent"`
	Remaining float64   `json:"remaining_percent"`
}

// GraphCapture is populated by the same render call that writes the terminal.
// Export never recomputes the graph or samples a newer snapshot.
type GraphCapture struct {
	Lines       []string
	Start, End  time.Time
	Left, Demo  bool
	Note, Extra string
	Points      []ExportPoint
}

func exportPoints(curves []series, start, end time.Time) []ExportPoint {
	rows := []ExportPoint{}
	for _, c := range curves {
		for _, p := range c.points {
			if !p.At.Before(start) && !p.At.After(end) && p.Used >= 0 && p.Used <= 100 {
				rows = append(rows, ExportPoint{string(c.tag), p.At, p.Used, 100 - p.Used})
			}
		}
	}
	return rows
}

type textRun struct {
	Text, Color string
	Bold        bool
}

const defaultFG = "#cdd6f4"

// The graph renderer emits SGR only: reset, bold, truecolor and xterm-256 foreground.
func runs(line string) []textRun {
	var out []textRun
	color := defaultFG
	heavy := false
	for len(line) > 0 {
		if strings.HasPrefix(line, "\x1b[") {
			i := strings.IndexByte(line, 'm')
			if i < 0 {
				break
			}
			fields := strings.Split(line[2:i], ";")
			for j := 0; j < len(fields); j++ {
				n, err := strconv.Atoi(fields[j])
				if fields[j] == "" {
					n = 0
					err = nil
				}
				if err != nil {
					continue
				}
				switch n {
				case 0:
					color = defaultFG
					heavy = false
				case 1:
					heavy = true
				case 22:
					heavy = false
				case 39:
					color = defaultFG
				case 38:
					if j+2 < len(fields) && fields[j+1] == "5" {
						v, err := strconv.Atoi(fields[j+2])
						if err == nil && v >= 0 && v <= 255 {
							color = xtermColor(v)
						}
						j += 2
					} else if j+4 < len(fields) && fields[j+1] == "2" {
						r, e1 := strconv.Atoi(fields[j+2])
						g, e2 := strconv.Atoi(fields[j+3])
						b, e3 := strconv.Atoi(fields[j+4])
						if e1 == nil && e2 == nil && e3 == nil && r >= 0 && r <= 255 && g >= 0 && g <= 255 && b >= 0 && b <= 255 {
							color = fmt.Sprintf("#%02x%02x%02x", r, g, b)
						}
						j += 4
					}
				}
			}
			line = line[i+1:]
			continue
		}
		i := strings.IndexByte(line, 27)
		if i < 0 {
			i = len(line)
		}
		if i == 0 {
			line = line[1:]
			continue
		}
		out = append(out, textRun{line[:i], color, heavy})
		line = line[i:]
	}
	return out
}
func xtermColor(n int) string {
	if n < 16 {
		return []string{"#000000", "#800000", "#008000", "#808000", "#000080", "#800080", "#008080", "#c0c0c0", "#808080", "#ff0000", "#00ff00", "#ffff00", "#0000ff", "#ff00ff", "#00ffff", "#ffffff"}[n]
	}
	if n >= 232 {
		v := 8 + (n-232)*10
		return fmt.Sprintf("#%02x%02x%02x", v, v, v)
	}
	n -= 16
	v := []int{0, 95, 135, 175, 215, 255}
	return fmt.Sprintf("#%02x%02x%02x", v[n/36], v[n/6%6], v[n%6])
}
func plainGraph(lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		for _, r := range runs(line) {
			b.WriteString(r.Text)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// SVG is a text-cell rendering, not a vector replot. It retains the exact
// characters, spaces, axis labels, overlap markers and foreground colors.
func textSVG(lines []string) string {
	const cell, lineH, margin = 9, 18, 12
	width := 0
	for _, line := range lines {
		n := 0
		for _, r := range runs(line) {
			n += utf8.RuneCountInString(r.Text)
		}
		if n > width {
			width = n
		}
	}
	w, h := width*cell+2*margin, len(lines)*lineH+2*margin
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d"><rect width="100%%" height="100%%" fill="#1e1e2e"/><g font-family="JetBrainsMono Nerd Font Mono, JetBrains Mono, Menlo, DejaVu Sans Mono, monospace" font-size="15" xml:space="preserve">`, w, h, w, h)
	for y, line := range lines {
		x := margin
		for _, r := range runs(line) {
			n := utf8.RuneCountInString(r.Text)
			if strings.TrimSpace(r.Text) != "" {
				weight := "normal"
				if r.Bold {
					weight = "bold"
				}
				fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s" font-weight="%s" textLength="%d" lengthAdjust="spacingAndGlyphs">%s</text>`, x, margin+13+y*lineH, r.Color, weight, n*cell, html.EscapeString(r.Text))
			}
			x += n * cell
		}
	}
	b.WriteString("</g></svg>\n")
	return b.String()
}
func exportCapture(c GraphCapture) (string, error) {
	if len(c.Lines) == 0 {
		return "", fmt.Errorf("no graph visible; enlarge terminal")
	}
	prefix := "quota-export-"
	if c.Demo {
		prefix = "quota-demo-export-"
	}
	dir, e := os.MkdirTemp(".", prefix+c.End.Local().Format("20060102-150405")+"-")
	if e != nil {
		return "", e
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	files := map[string]string{
		"graph.ansi": strings.Join(c.Lines, "\n") + "\n",
		"graph.txt":  plainGraph(c.Lines),
		"graph.svg":  textSVG(c.Lines),
	}
	for name, content := range files {
		if e = os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); e != nil {
			return "", e
		}
	}
	f, e := os.OpenFile(filepath.Join(dir, "history.csv"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	w := csv.NewWriter(f)
	w.Write([]string{"series", "timestamp", "used_percent", "remaining_percent"})
	for _, r := range c.Points {
		w.Write([]string{r.Series, r.At.Format(time.RFC3339Nano), strconv.FormatFloat(r.Used, 'f', 4, 64), strconv.FormatFloat(r.Remaining, 'f', 4, 64)})
	}
	w.Flush()
	e = w.Error()
	ce := f.Close()
	if e != nil {
		return "", e
	}
	if ce != nil {
		return "", ce
	}
	mode := "used"
	if c.Left {
		mode = "remaining"
	}
	b, e := json.MarshalIndent(map[string]any{"start": c.Start, "end": c.End, "mode": mode, "comparison": c.Note, "extra": c.Extra, "demo": c.Demo, "observations": c.Points}, "", "  ")
	if e != nil {
		return "", e
	}
	if e = os.WriteFile(filepath.Join(dir, "history.json"), b, 0600); e != nil {
		return "", e
	}
	ok = true
	return dir, nil
}
