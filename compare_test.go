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
