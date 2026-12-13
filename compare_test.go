package main

import (
	"math"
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
	for _,tc:=range []struct{mask int;tags string}{{0,""},{1,"cxam"},{2,"CXAM"},{3,"cxamCXAM"}} {
		curves:=periodComparison(s,tc.mask,"gemini",now,time.Hour)
		if len(curves)!=len(tc.tags){t.Fatal(tc,curves)}
		for i,c:=range curves {if c.tag!=rune(tc.tags[i])||len(c.points)!=1{t.Fatal(c)};if c.tag=='A'&&c.points[0].Used!=31{t.Fatal(c)}}
	}
}
func TestWeeklySolid(t *testing.T) {
	now:=time.Unix(1800000000,0)
	a:=[]Point{{now.Add(-4*time.Minute),50},{now.Add(-time.Minute),50}}
	if got:=weeklyPlot(a,now,5*time.Minute,11,5,false)[2];got!="  ●━━━━━●  "{t.Fatal(got)}
	if got:=plot(a,now,5*time.Minute,11,5,false)[2];got!="  ●·····●  "{t.Fatal(got)}
}
