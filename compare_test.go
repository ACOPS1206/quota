package main

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestMeanThree(t *testing.T) {
	now := time.Unix(1800000000, 0).Add(4 * time.Minute)
	ts := now.Add(-time.Minute)
	a := [3][]Point{{{ts, 10}}, {{ts, 40}}, {{ts, 70}}}
	got := mean3(a, now, time.Hour)
	if len(got) != 1 || math.Abs(got[0].Used-40) > 0.001 {
		t.Fatal(got)
	}
	a[2] = nil
	if len(mean3(a, now, time.Hour)) != 0 {
		t.Fatal("missing provider averaged")
	}
}

func TestPeriodComparison(t *testing.T) {
	now:=time.Unix(1800000000,0).Add(time.Minute)
	s:=Snapshot{H:History{}}
	for i:=range s.P {s.P[i]=demoProvider(i,now)}
	s.P[2].Windows=[]Window{{ID:"extra:native:gemini/five",Minutes:300},{ID:"extra:native:gemini/week",Minutes:10080},{ID:"extra:native:other/week",Minutes:10080}}
	for i,p:=range s.P {for j,w:=range p.Windows {s.H[key(i,w)]=[]Point{{now.Add(-time.Minute),float64(10+i*10+j)}}}}
	for _,tc:=range []struct{mask int;tags string}{{0,""},{1,"CXAM"},{2,"cxam"},{3,"CXAMcxam"}} {
		curves:=periodComparison(s,tc.mask,"gemini",now,time.Hour)
		if len(curves)!=len(tc.tags){t.Fatal(tc,curves)}
		for i,c:=range curves {if c.tag!=rune(tc.tags[i])||len(c.points)!=1{t.Fatal(c)};if c.tag=='a'&&c.points[0].Used!=31{t.Fatal(c)}}
	}
}
func TestPeriodGraphGlyphs(t *testing.T) {
	now := time.Unix(1800000000, 0)
	points := []Point{{now.Add(-4*time.Minute), 50}, {now.Add(-time.Minute), 50}}
	five := series{'C', colors[0], points}
	week := series{'c', colors[0], points}
	got := plainGraph(overlayStyled([]series{five}, now, 5*time.Minute, 11, 5, false, true))
	original := plainGraph(overlay([]series{five}, now, 5*time.Minute, 11, 5, false))
	if got != original || !strings.Contains(got, "C·····C") {
		t.Fatal(got, original)
	}
	got = plainGraph(overlayStyled([]series{week}, now, 5*time.Minute, 11, 5, false, true))
	if !strings.Contains(got, "·······") || strings.ContainsAny(got, "cCxXaAmM●━│") {
		t.Fatal(got)
	}
	got = plainGraph(overlayStyled([]series{five, week}, now, 5*time.Minute, 11, 5, false, true))
	if !strings.Contains(got, "C·····C") {
		t.Fatal(got)
	}
	// An isolated weekly observation uses a single dot, never a letter.
	got = plainGraph(overlayStyled([]series{{'a', colors[2], points[:1]}}, now, 5*time.Minute, 11, 5, false, true))
	if strings.Count(got, "·") != 1 || strings.ContainsAny(got, "aA●") {
		t.Fatal(got)
	}
}

func TestWeeklyDottedGap(t *testing.T) {
	now := time.Unix(1800000000, 0)
	points := []Point{{now.Add(-10*time.Minute), 50}, {now, 50}}
	got := plainGraph(overlayStyled([]series{{'c', colors[0], points}}, now, 10*time.Minute, 11, 5, false, true))
	if !strings.Contains(got, "·         ·") || strings.Count(got, "·") != 2 {
		t.Fatal(got)
	}
}

func TestOverlapRotatesSampleLabels(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var points []Point
	for i := 10; i >= 0; i -= 2 {
		points = append(points, Point{now.Add(-time.Duration(i)*time.Minute), 100})
	}
	curves := []series{
		{'C', colors[0], points},
		{'X', colors[1], points},
		{'A', colors[2], points},
		{'M', "\x1b[38;5;220m", points},
	}
	for _, periods := range []bool{false, true} {
		row := overlayStyled(curves, now, 10*time.Minute, 11, 5, false, periods)[0]
		if got := plainGraph([]string{row}); got != "C·X·A·M·C·X\n" {
			t.Fatalf("unexpected rendered row: %q", got)
		}
		for _, s := range curves {
			if !strings.Contains(row, s.color+string(s.tag)+reset) {
				t.Fatalf("missing original color for %c: %q", s.tag, row)
			}
		}
	}
}

func TestOverlapRotatesWeeklyDotColors(t *testing.T) {
	now := time.Unix(1800000000, 0)
	points := []Point{{now.Add(-6*time.Minute), 50}, {now.Add(-3*time.Minute), 50}, {now, 50}}
	curves := []series{
		{'c', colors[0], points},
		{'x', colors[1], points},
		{'a', colors[2], points},
	}
	row := overlayStyled(curves, now, 6*time.Minute, 7, 5, false, true)[2]
	if got := plainGraph([]string{row}); got != "·······\n" {
		t.Fatalf("unexpected rendered row: %q", got)
	}
	for _, s := range curves {
		if !strings.Contains(row, s.color+"·"+reset) {
			t.Fatalf("missing weekly color for %c: %q", s.tag, row)
		}
	}
	if !strings.HasPrefix(row, colors[0]+"·"+reset+colors[1]+"·"+reset+colors[2]+"·"+reset) {
		t.Fatal("dots must rotate through series", row)
	}
}
