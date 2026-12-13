package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	h := History{}
	now := time.Now()
	appendPoint(h, "x", Point{now, 25})
	appendPoint(h, "x", Point{now, 50})
	if len(h["x"]) != 1 {
		t.Fatal("duplicate")
	}
	path := filepath.Join(t.TempDir(), "history.json")
	if e := save(path, h); e != nil {
		t.Fatal(e)
	}
	if len(load(path)["x"]) != 1 {
		t.Fatal("load")
	}
	st, _ := os.Stat(path)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal("permissions")
	}
}
func TestPlot(t *testing.T) {
	now := time.Now()
	g := plot([]Point{{now.Add(-time.Hour), 0}, {now, 100}}, now, time.Hour, 20, 5, false)
	if !strings.HasPrefix(g[4], "●") || !strings.HasSuffix(g[0], "●") {
		t.Fatalf("bad plot: %v", g)
	}
	if strings.Contains(strings.Join(g, ""), "·") {
		t.Fatal("filled unobserved gap")
	}
}
func TestRender(t *testing.T) {
	s := Snapshot{H: History{}}
	seedDemo(&s)
	for _, w := range []int{55, 80, 100, 140} {
		for _, h := range []int{18, 24, 30, 40} {
			out := render(s, w, h, 1, 0, 0, false, true)
			if !strings.Contains(out, "DEMO") || len(strings.Split(out, "\r\n")) != h {
				t.Fatalf("layout %dx%d", w, h)
			}
		}
	}
}
