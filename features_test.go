package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPan(t *testing.T) {
	n := time.Now()
	e := pan(time.Time{}, n, time.Hour, true)
	if !e.Equal(n.Add(-15 * time.Minute)) {
		t.Fatal(e)
	}
	if !pan(e, n, time.Hour, false).IsZero() {
		t.Fatal("not live")
	}
	if !clampEnd(n.Add(-9*24*time.Hour), n, time.Hour).Equal(n.Add(-167 * time.Hour)) {
		t.Fatal("bad bound")
	}
}
func TestExport(t *testing.T) {
	wd, _ := os.Getwd()
	if e := os.Chdir(t.TempDir()); e != nil {
		t.Fatal(e)
	}
	defer os.Chdir(wd)
	s := Snapshot{H: History{}}
	seedDemo(&s)
	var c GraphCapture
	frame := renderCaptured(s, 100, 30, 0, 0, 0, true, true, time.Time{}, "", &c)
	dir, e := exportCapture(c)
	if !strings.Contains(frame, strings.Join(c.Lines, "\r\n")) {
		t.Fatal("export is not the displayed frame")
	}
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "history.json"))
	if e != nil {
		t.Fatal(e)
	}
	var d struct {
		Mode         string
		Observations []ExportPoint
	}
	if e = json.Unmarshal(b, &d); e != nil || d.Mode != "remaining" || len(d.Observations) == 0 {
		t.Fatal(e, d.Mode)
	}
	for _, r := range d.Observations {
		if r.Used+r.Remaining != 100 {
			if x := r.Used + r.Remaining - 100; x > 1e-8 || x < -1e-8 {
				t.Fatal(r)
			}
		}
	}
	svg, e := os.ReadFile(filepath.Join(dir, "graph.svg"))
	if e != nil || !strings.Contains(string(svg), "<text") || strings.Contains(string(svg), "<circle") || strings.Contains(string(svg), "<path") {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, "history.csv")); e != nil {
		t.Fatal(e)
	}
	ansi, e := os.ReadFile(filepath.Join(dir, "graph.ansi"))
	if e != nil || string(ansi) != strings.Join(c.Lines, "\n")+"\n" {
		t.Fatal("ANSI frame mismatch", e)
	}
	txt, e := os.ReadFile(filepath.Join(dir, "graph.txt"))
	if e != nil || string(txt) != plainGraph(c.Lines) || strings.Contains(string(txt), "\x1b") {
		t.Fatal("plain mismatch", e)
	}
	if !strings.Contains(filepath.Base(dir), "quota-demo-export-") {
		t.Fatal("demo not marked")
	}
	if _, e = exportCapture(GraphCapture{}); e == nil {
		t.Fatal("invisible graph export")
	}
}
func TestCaptureColors(t *testing.T) {
	line := bold + "+" + reset + colors[0] + "C" + reset + "  " + "\x1b[38;5;220mM" + reset + "│"
	r := runs(line)
	if len(r) != 5 || !r[0].Bold || r[1].Color != "#fab387" || r[3].Color != "#ffd700" || plainGraph([]string{line}) != "+C  M│\n" {
		t.Fatal(r)
	}
	svg := textSVG([]string{line})
	if !strings.Contains(svg, "#ffd700") || !strings.Contains(svg, "│") {
		t.Fatal(svg)
	}

}
func TestNative(t *testing.T) {
	t.Setenv("QUOTA_HOME", t.TempDir())
	a, e := parseClaude([]byte(`{"rate_limits":{"five_hour":{"used_percentage":25},"seven_day":{"used_percentage":0}}}`))
	if e != nil || len(a.Buckets) != 2 {
		t.Fatal(e)
	}
	if e = store(a); e != nil {
		t.Fatal(e)
	}
	q, e := nativeFetch(context.Background(), "claude")
	if e != nil || q.State != "CACHED" || q.Windows[0].ID != "primary" || *q.Windows[0].Used != 25 {
		t.Fatal(q, e)
	}
	c, e := parseCodex([]byte(`{"rateLimits":{"primary":{"usedPercent":25,"windowDurationMins":300}}}`))
	if e != nil || *c.Buckets[0].Remaining != 75 {
		t.Fatal(c, e)
	}
	g, e := parseAgy([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini","buckets":[{"id":"5h","remaining_fraction":0.9,"window":"5h"}]}]}}}`))
	if e != nil || *g.Buckets[0].Remaining != 90 {
		t.Fatal(g, e)
	}
}

func TestClaudeMissingWindows(t *testing.T) {
	t.Setenv("QUOTA_HOME", t.TempDir())
	for _, tc := range []struct {
		input string
		five, week *float64
	}{
		{`{"rate_limits":{"seven_day":{"used_percentage":11}}}`, nil, pct(11)},
		{`{"rate_limits":{"five_hour":{"used_percentage":0}}}`, pct(0), nil},
		{`{"rate_limits":{"five_hour":{"used_percentage":23},"seven_day":{"used_percentage":11}}}`, pct(23), pct(11)},
	} {
		s, err := parseClaude([]byte(tc.input))
		if err != nil {
			t.Fatal(err)
		}
		if err = store(s); err != nil {
			t.Fatal(err)
		}
		p, err := nativeFetch(context.Background(), "claude")
		if err != nil || len(p.Windows) != 2 {
			t.Fatal(p, err)
		}
		for i, want := range []*float64{tc.five, tc.week} {
			w := p.Windows[i]
			if w.ID != []string{"primary", "secondary"}[i] || w.Minutes != []int{300, 10080}[i] {
				t.Fatal(w)
			}
			if (w.Used == nil) != (want == nil) || (want != nil && *w.Used != *want) {
				t.Fatalf("window %d: got %v want %v", i, w.Used, want)
			}
		}
	}
}

func TestClaudePartialCacheRecovery(t *testing.T) {
	t.Setenv("QUOTA_HOME",t.TempDir())
	now:=time.Now().Unix()
	a:=Sample{Provider:"claude",Source:"statusline",At:now-60,Buckets:[]Bucket{{ID:"five_hour",Label:"five_hour",Remaining:pct(93),Reset:now+1800,NativeWindow:300}}}
	if e:=store(a);e!=nil{t.Fatal(e)}
	b:=Sample{Provider:"claude",Source:"statusline",At:now,Buckets:[]Bucket{{ID:"seven_day",Label:"seven_day",Remaining:pct(87),Reset:now+86400,NativeWindow:10080}}}
	if e:=store(b);e!=nil{t.Fatal(e)}
	p,e:=nativeFetch(context.Background(),"claude")
	if e!=nil||p.State!="STALE"||p.Windows[0].Used==nil||*p.Windows[0].Used!=7{t.Fatal(p,e)}
}
