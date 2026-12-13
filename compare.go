package main

import (
	"fmt"
	"strings"
	"time"
)

type series struct {
	tag    rune
	color  string
	points []Point
}

// One observed sample per provider per 5-minute bucket; mean only if all 3 exist.
func mean3(a [3][]Point, now time.Time, span time.Duration) []Point {
	type bucket struct {
		p  [3]Point
		ok [3]bool
	}
	bins := map[int64]bucket{}
	for i, points := range a {
		for _, p := range points {
			if p.At.Before(now.Add(-span)) || p.At.After(now) || p.Used < 0 || p.Used > 100 {
				continue
			}
			k := p.At.Unix() / 300
			b := bins[k]
			if !b.ok[i] || p.At.After(b.p[i].At) {
				b.p[i], b.ok[i] = p, true
			}
			bins[k] = b
		}
	}
	var out []Point
	for k := now.Add(-span).Unix() / 300; k <= now.Unix()/300; k++ {
		b := bins[k]
		if !b.ok[0] || !b.ok[1] || !b.ok[2] {
			continue
		}
		t := b.p[0].At
		for _, p := range b.p {
			if p.At.After(t) {
				t = p.At
			}
		}
		out = append(out, Point{t, (b.p[0].Used + b.p[1].Used + b.p[2].Used) / 3})
	}
	return out
}

func comparison(s Snapshot, selected, win int, now time.Time, span time.Duration) (string, []series, string) {
	slot := "primary"
	var extra *Window
	if win >= 0 && win < len(s.P[selected].Windows) {
		w := s.P[selected].Windows[win]
		if strings.HasPrefix(w.ID, "extra:") {
			extra = &w
			if selected == 2 && w.Minutes == 10080 {
				slot = "secondary"
			}
		} else {
			slot = w.ID
		}
	}
	var a [3][]Point
	var duration [3]string
	var minutes [3]int
	var lines []series
	for i, p := range s.P {
		duration[i] = "?"
		if i == 2 && extra != nil && selected == 2 {
			a[i] = s.H[key(i, *extra)]
			minutes[i] = extra.Minutes
			if extra.Minutes > 0 {
				duration[i] = fmt.Sprintf("%dm", extra.Minutes)
			}
			lines = append(lines, series{'A', colors[i], a[i]})
			continue
		}
		for _, w := range p.Windows {
			if w.ID == slot {
				a[i] = s.H[key(i, w)]
				if w.Minutes > 0 {
					duration[i] = fmt.Sprintf("%gm", float64(w.Minutes))
					minutes[i] = w.Minutes
				}
				break
			}
		}
		lines = append(lines, series{[]rune("CXA")[i], colors[i], a[i]})
	}
	if minutes[0] > 0 && minutes[0] == minutes[1] && minutes[1] == minutes[2] {
		lines = append(lines, series{'M', "\x1b[38;5;220m", mean3(a, now, span)})
	}
	note := fmt.Sprintf("%s C/X/A: %s/%s/%s", slot, duration[0], duration[1], duration[2])
	if extra != nil && selected != 2 {
		lines = append(lines, series{'E', "\x1b[38;5;213m", s.H[key(selected, *extra)]})
		return note, lines, "E: " + names[selected] + " / " + extra.Label
	}
	if extra != nil && selected == 2 {
		return note, lines, "A: " + extra.Label
	}
	return note, lines, ""
}

// Overlay the existing time-based plots. Overlapping series alternate in their own colors.
func overlay(ss []series, now time.Time, span time.Duration, w, h int, left bool) []string {
	return overlayStyled(ss,now,span,w,h,left,false)
}
func overlayStyled(ss []series, now time.Time, span time.Duration, w, h int, left, periods bool) []string {
	// Lowercase tags are internal identifiers for the marker-free dotted weekly series.
	// Never render those identifiers; retain uppercase sample labels for 5h.
	isWeekly := func(s series) bool { return periods && s.tag >= 'a' && s.tag <= 'z' }
	grids := make([][]string, len(ss))
	for i, s := range ss {
		grids[i] = plot(s.points, now, span, w, h, left)
	}
	out := make([]string, h)
	for y := 0; y < h; y++ {
		rows := make([][]rune, len(ss))
		for i := range ss {
			rows[i] = []rune(grids[i][y])
		}
		var b strings.Builder
		// Track each collision set independently, per row. Counting collisions
		// rather than using x%N also rotates fairly for sparsely spaced samples.
		turns := map[string]int{}
		candidates := make([]int, 0, len(ss))
		choose := func(kind byte, a []int) int {
			if len(a) == 1 {
				return a[0]
			}
			var key strings.Builder
			key.WriteByte(kind)
			for _, i := range a {
				key.WriteRune(rune(i))
			}
			k := key.String()
			winner := a[turns[k]%len(a)]
			turns[k]++
			return winner
		}
		for x := 0; x < w; x++ {
			candidates = candidates[:0]
			for i := range ss {
				if rows[i][x] == '●' && !isWeekly(ss[i]) {
					candidates = append(candidates, i)
				}
			}
			// Preserve actual 5h observation labels above interpolated dots.
			if len(candidates) > 0 {
				winner := choose('s', candidates)
				b.WriteString(ss[winner].color + string(ss[winner].tag) + reset)
				continue
			}
			// Weekly observations stay dots even when several curves overlap.
			for i := range ss {
				if rows[i][x] == '·' || (isWeekly(ss[i]) && rows[i][x] == '●') {
					candidates = append(candidates, i)
				}
			}
			if len(candidates) > 0 {
				winner := choose('d', candidates)
				b.WriteString(ss[winner].color + "·" + reset)
			} else {
				b.WriteByte(' ')
			}
		}
		out[y] = b.String()
	}
	return out
}

func agyGroup(w Window) string {
	if w.ID == "primary" || w.ID == "secondary" {
		return "default"
	}
	if !strings.HasPrefix(w.ID, "extra:native:") {
		return ""
	}
	id := strings.TrimPrefix(w.ID, "extra:native:")
	if i := strings.LastIndex(id, "/"); i > 0 {
		return id[:i]
	}
	return ""
}
func agyGroups(p Provider) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range p.Windows {
		g := agyGroup(w)
		if g != "" && !seen[g] && (w.Minutes == 300 || w.Minutes == 10080) {
			out = append(out, g)
			seen[g] = true
		}
	}
	return out
}
func periodWindow(p Provider, i, minutes int, group string) *Window {
	slot := "primary"
	if minutes == 10080 {
		slot = "secondary"
	}
	var found *Window
	for j := range p.Windows {
		w := &p.Windows[j]
		if w.Minutes != minutes {
			continue
		}
		if i == 2 {
			if group == "" || agyGroup(*w) != group {
				continue
			}
		} else if w.ID != slot {
			continue
		}
		if found != nil {
			return nil // ambiguous buckets are not combined
		}
		found = w
	}
	return found
}
func periodComparison(s Snapshot, mask int, group string, now time.Time, span time.Duration) []series {
	var out []series
	for _, p := range []struct {
		bit, minutes int
		tags string
	}{{1,300,"CXAM"},{2,10080,"cxam"}} {
		if mask&p.bit == 0 {
			continue
		}
		var a [3][]Point
		for i, provider := range s.P {
			if w := periodWindow(provider,i,p.minutes,group); w != nil {
				a[i] = s.H[key(i,*w)]
			}
			out = append(out,series{rune(p.tags[i]),colors[i],a[i]})
		}
		if m := mean3(a,now,span); len(m)>0 {
			out = append(out,series{rune(p.tags[3]),"\x1b[38;5;220m",m})
		}
	}
	return out
}
