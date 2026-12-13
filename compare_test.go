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
