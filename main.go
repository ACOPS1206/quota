package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

var ids = []string{"claude", "codex", "antigravity"}
var names = []string{"Claude Code", "Codex", "Antigravity"}
// Original quota-go-v2 ANSI palette, shared by graph and provider bars.
var colors = []string{"\x1b[38;5;216m", "\x1b[38;5;121m", "\x1b[38;5;111m"}

const reset = "\x1b[0m"
const dim = "\x1b[38;2;147;153;178m"
const graphDim = "\x1b[38;5;244m"
const bold = "\x1b[1m"

type Window struct {
	ID, Label string
	Used      *float64
	Minutes   int
	Reset     time.Time
}
type Provider struct {
	Windows      []Window
	State, Error string
	Measured     time.Time
	Tokens       *int64
	TokenStale   bool
}
type Point struct {
	At   time.Time `json:"at"`
	Used float64   `json:"used"`
}
type History map[string][]Point
type Snapshot struct {
	Remote, RemoteDemo bool
	P            [3]Provider
	H            History
	Busy         bool
	Next         time.Time
	HistoryError bool
}

// Keep untrusted provider labels out of terminal control sequences. ASCII keeps layout predictable.
func safe(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 32 && r <= 126 && !unicode.IsControl(r) {
			b.WriteRune(r)
		} else if !unicode.IsControl(r) {
			b.WriteByte('?')
		}
		if b.Len() >= 100 {
			break
		}
	}
	return b.String()
}
func key(i int, w Window) string { return ids[i] + "/" + w.ID + "/" + strconv.Itoa(w.Minutes) }
func appendPoint(h History, k string, p Point) {
	if math.IsNaN(p.Used) || p.Used < 0 || p.Used > 100 || p.At.IsZero() {
		return
	}
	a := h[k]
	if len(a) > 0 && !p.At.After(a[len(a)-1].At) {
		return
	}
	h[k] = append(a, p)
}
func prune(h History, now time.Time) {
	for k, a := range h {
		j := 0
		for j < len(a) && a[j].At.Before(now.Add(-7*24*time.Hour)) {
			j++
		}
		a = a[j:]
		if len(a) > 21000 {
			a = a[len(a)-21000:]
		}
		if len(a) == 0 {
			delete(h, k)
		} else {
			h[k] = a
		}
	}
}
func load(path string) History {
	h := History{}
	b, e := os.ReadFile(path)
	if e == nil && len(b) < 32<<20 {
		if json.Unmarshal(b, &h) != nil || h == nil {
			h = History{}
		}
	}
	prune(h, time.Now())
	return h
}
func save(path string, h History) error {
	if path == "" {
		return nil
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	b, e := json.Marshal(h)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".quota-history-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func demoProvider(i int, now time.Time) Provider {
	p := Provider{State: "DEMO", Measured: now}
	for j := 0; j < 2; j++ {
		v := math.Mod(float64(23+i*18+j*13)+float64(now.Unix()%1800)/180, 100)
		p.Windows = append(p.Windows, Window{[]string{"primary", "secondary"}[j], []string{"5h window", "Weekly"}[j], &v, []int{300, 10080}[j], now.Add(time.Duration(2+i+j*60) * time.Hour)})
	}
	t := int64(124000 + i*18700)
	p.Tokens = &t
	return p
}
func seedDemo(s *Snapshot) {
	now := time.Now()
	for i := range ids {
		s.P[i] = demoProvider(i, now)
		for j, w := range s.P[i].Windows {
			for n := 120; n >= 0; n-- {
				t := now.Add(-time.Duration(n) * 3 * time.Minute)
				v := math.Mod(float64(14+i*18+j*13)+float64(120-n)*.52, 100)
				appendPoint(s.H, key(i, w), Point{t, v})
			}
		}
	}
}

type Monitor struct {
	remote *remoteClient
	mu       sync.Mutex
	s        Snapshot
	path     string
	interval time.Duration
	demo     bool
	refresh  chan struct{}
}

func (m *Monitor) snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.s
	s.H = History{}
	for k, v := range m.s.H {
		s.H[k] = append([]Point(nil), v...)
	}
	return s
}
func (m *Monitor) loop(ctx context.Context) {
	if m.remote != nil {
		m.remoteLoop(ctx)
		return
	}
	for {
		start := time.Now()
		m.mu.Lock()
		m.s.Busy = true
		m.mu.Unlock()
		var wg sync.WaitGroup
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				var p Provider
				var e error
				if m.demo {
					p = demoProvider(i, time.Now())
				} else {
					p, e = nativeFetch(ctx, ids[i])
				}
				m.mu.Lock()
				old := m.s.P[i]
				if e != nil {
					old.Error = safe(e.Error())
					old.State = "ERROR"
					if len(old.Windows) > 0 {
						old.State = "STALE"
					}
					p = old
				} else {
					if !m.demo {
						if observationStale(ids[i], p.Measured, m.interval, time.Now()) {
							p.State = "STALE"
						}
					}
					if p.State != "STALE" {
						for _, w := range p.Windows {
							if w.Used != nil {
								appendPoint(m.s.H, key(i, w), Point{p.Measured, *w.Used})
							}
						}
					}
				}
				m.s.P[i] = p
				m.mu.Unlock()
			}(i)
		}
		wg.Wait()
		m.mu.Lock()
		prune(m.s.H, time.Now())
		if !m.demo {
			m.s.HistoryError = save(m.path, m.s.H) != nil
		}
		m.s.Busy = false
		wait := m.interval - time.Since(start)
		if wait < 5*time.Second {
			wait = 5 * time.Second
		}
		m.s.Next = time.Now().Add(wait)
		m.mu.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.refresh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Claude's statusLine fallback is event-driven, not tied to our polling rate.
// Keep its original timestamp and still expire cached observations after 15m.
func observationStale(id string, measured time.Time, interval time.Duration, now time.Time) bool {
	maxAge := 2 * interval
	if id == "claude" {
		maxAge = 15 * time.Minute
	}
	return now.Sub(measured) > maxAge
}

func clip(s string, n int) string {
	if n < 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > n {
		if n < 2 {
			return string(r[:n])
		}
		return string(r[:n-1]) + "…"
	}
	return s
}
func pad(s string, n int) string {
	s = clip(s, n)
	return s + strings.Repeat(" ", max(0, n-len([]rune(s))))
}
func display(v float64, left bool) float64 {
	if left {
		return 100 - v
	}
	return v
}
func countdown(t time.Time) string {
	if t.IsZero() {
		return "--"
	}
	d := time.Until(t)
	if d <= 0 {
		return "due"
	}
	if d >= 24*time.Hour {
		return fmt.Sprintf("%dd %02dh", int(d.Hours())/24, int(d.Hours())%24)
	}
	return fmt.Sprintf("%02d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
}
func value(w Window, left bool) string {
	if w.Used == nil {
		return "  --  "
	}
	return fmt.Sprintf("%5.1f%%", display(*w.Used, left))
}
func bar(w Window, left bool, n int, c string) string {
	if w.Used == nil {
		return dim + strings.Repeat("░", n) + reset
	}
	v := display(*w.Used, left)
	k := min(n, max(0, int(math.Round(v*float64(n)/100))))
	return c + strings.Repeat("█", k) + dim + strings.Repeat("░", n-k) + reset
}

var ranges = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}
var rangeNames = []string{"1h", "6h", "24h", "7d"}

// Plot observed samples against elapsed time, not sample count. Unobserved time stays blank.
func plot(a []Point, now time.Time, span time.Duration, width, height int, left bool) []string {
	grid := make([][]rune, height)
	for y := range grid {
		grid[y] = make([]rune, width)
		for x := range grid[y] {
			grid[y][x] = ' '
		}
	}
	prevX, prevY := -1, -1
	var prevT time.Time
	start := now.Add(-span)
	for _, p := range a {
		if p.At.Before(start) || p.At.After(now) || p.Used < 0 || p.Used > 100 {
			continue
		}
		x := int(math.Round(float64(p.At.Sub(start)) / float64(span) * float64(width-1)))
		y := int(math.Round((100 - display(p.Used, left)) / 100 * float64(height-1)))
		if x < 0 || x >= width || y < 0 || y >= height {
			continue
		}
		if prevX >= 0 && x > prevX && p.At.Sub(prevT) <= 5*time.Minute {
			for j := prevX + 1; j < x; j++ {
				yy := int(math.Round(float64(prevY) + float64(y-prevY)*float64(j-prevX)/float64(x-prevX)))
				grid[yy][j] = '·'
			}
		}
		grid[y][x] = '●'
		prevX, prevY, prevT = x, y, p.At
	}
	out := make([]string, height)
	for i, g := range grid {
		out[i] = string(g)
	}
	return out
}
func spark(a []Point, now time.Time, span time.Duration, n int, left bool) string {
	b := make([]rune, n)
	for i := range b {
		b[i] = '·'
	}
	for _, p := range a {
		if p.At.Before(now.Add(-span)) || p.At.After(now) || p.Used < 0 || p.Used > 100 {
			continue
		}
		x := min(n-1, int(float64(p.At.Sub(now.Add(-span)))/float64(span)*float64(n)))
		b[x] = []rune("▁▂▃▄▅▆▇█")[min(7, int(display(p.Used, left)*8/100))]
	}
	return string(b)
}
func render(s Snapshot, width, height, selected, win, ri int, left, demo bool) string {
	return renderAt(s, width, height, selected, win, ri, left, demo, time.Time{}, "")
}
func renderAt(s Snapshot, width, height, selected, win, ri int, left, demo bool, end time.Time, notice string) string {
	return renderCaptured(s, width, height, selected, win, ri, left, demo, end, notice, nil)
}

func renderCaptured(s Snapshot, width, height, selected, win, ri int, left, demo bool, end time.Time, notice string, capture *GraphCapture) string {
	if capture != nil {
		*capture = GraphCapture{}
	}
	width = min(width, 140)
	if width < 55 || height < 18 {
		return "Terminal too small (minimum 55×18). Resize or press q.\r\n"
	}
	var lines []string
	add := func(x string) { lines = append(lines, x) }
	now := time.Now()
	mode := "USED"
	if left {
		mode = "LEFT"
	}
	state := "LIVE"
	if s.Remote {
		state = "API / LIVE"
	}
	if demo {
		state = "DEMO / SYNTHETIC"
		if s.Remote { state = "API / DEMO" }
	}
	busy := "next " + countdown(s.Next)
	if s.Busy {
		busy = "collecting..."
	}
	add(bold + " quota_ " + reset + dim + "AI USAGE / " + state + " / " + mode + " / " + now.Format("15:04:05") + " / " + busy + reset)
	add(dim + strings.Repeat("─", width-1) + reset)
	for i, p := range s.P {
		mark := "  "
		if i == selected {
			mark = "▸ "
		}
		token := ""
		if p.Tokens != nil {
			token = fmt.Sprintf("local tokens %d", *p.Tokens)
			if p.TokenStale {
				token += "*"
			}
		}
		status := p.State
		if status == "" {
			status = "WAIT"
		}
		add(colors[i] + bold + mark + pad(names[i], 16) + reset + pad(status, 8) + dim + token + reset)
		if len(p.Windows) == 0 {
			add(dim + "    " + clip(p.Error, width-5) + reset)
			continue
		}
		maxRows := 2
		if height < 23 {
			maxRows = 1
		}
		if height >= 34 && i == selected {
			maxRows = 4
		}
		start := 0
		if i == selected && win >= maxRows {
			start = win - maxRows + 1
		}
		for j := start; j < len(p.Windows) && j < start+maxRows; j++ {
			w := p.Windows[j]
			prefix := "    "
			if i == selected && j == win {
				prefix = "  › "
			}
			n := max(8, min(32, width-48))
			labelW := min(17, width-40)
			line := prefix + pad(w.Label, labelW) + " " + bar(w, left, n, colors[i]) + " " + value(w, left) + "  " + dim + pad(countdown(w.Reset), 8) + reset
			add(line)
		}
		if p.Error != "" && height >= 28 {
			add(dim + "    " + clip(p.Error, width-5) + reset)
		}
	}
	add(dim + strings.Repeat("─", width-1) + reset)
	graphEnd := end
	if graphEnd.IsZero() {
		graphEnd = now
	}
	note, curves, extra := comparison(s, selected, win, graphEnd, ranges[ri])
	graphFirst := len(lines)
	add(bold + " " + rangeNames[ri] + " / " + mode + " / " + clip(note, width-17) + reset)
	add(colors[0] + " C Claude " + reset + colors[1] + " X Codex " + reset + colors[2] + " A Antigravity " + reset + "\x1b[38;5;220m M Mean(3) " + reset + "rotate overlap")
	if extra != "" {
		add("\x1b[38;5;213m" + clip(extra, width-1) + reset)
	}
	gh := min(10, height-len(lines)-3)
	if gh >= 3 {
		gw := width - 8
		for i, row := range overlay(curves, graphEnd, ranges[ri], gw, gh, left) {
			label := fmt.Sprintf("%3d", int(math.Round(100-float64(i)*100/float64(gh-1))))
			add(dim + label + " │" + reset + row)
		}
		add(dim + "    └" + strings.Repeat("─", gw) + reset)
		endLabel := "now"
		if !end.IsZero() {
			endLabel = graphEnd.Local().Format("01-02 15:04")
		}
		startLabel := graphEnd.Add(-ranges[ri]).Local().Format("01-02 15:04")
		if end.IsZero() { startLabel = "-" + rangeNames[ri] }
		add(dim + "     " + pad(startLabel, gw-len(endLabel)) + endLabel + reset)
		if capture != nil {
			*capture = GraphCapture{
				Lines: append([]string(nil), lines[graphFirst:]...),
				Start: graphEnd.Add(-ranges[ri]), End: graphEnd,
				Left: left, Demo: demo, Note: note, Extra: extra,
				Points: exportPoints(curves, graphEnd.Add(-ranges[ri]), graphEnd),
			}
		}
	} else {
		add(dim + " Enlarge terminal for graph." + reset)
	}

	if s.HistoryError && len(lines) < height-1 {
		add(" History write failed; current session still works.")
	}
	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	footer := " [1-3] provider [g] window [t] range [v] mode [h/l] pan [0] live [e] export [r] refresh [q] quit"
	if notice != "" {
		footer = notice + " | [e] export [q] quit"
	}
	add(dim + clip(footer, width-1) + reset)
	return strings.Join(lines, "\r\n")
}
// The interactive terminal and web view share the same graph/layout engine.
func renderShared(s Snapshot,width,height,periods,group,ri int,left,demo,classic bool,end time.Time,notice string,capture *GraphCapture) string {
	if capture!=nil {*capture=GraphCapture{}}
	if width<32||height<16 {return "Terminal too small (minimum 32x16). Resize or press q.\r\n"}
	width=min(180,width)
	f:=webFrame(s,viewOptions{cols:width,rows:height-2,periods:periods,group:group,span:ri,remaining:left,classic:classic,end:end},demo)
	if len(f.rawLines)>height-2 && !classic {
		f=webFrame(s,viewOptions{cols:width,rows:height-2,periods:periods,group:group,span:ri,remaining:left,classic:true,end:end},demo)
	}
	lines:=append([]string(nil),f.rawLines...)
	if len(lines)>height-2 {return "Enlarge terminal to display quota and graph. Resize or press q.\r\n"}
	if capture!=nil {
		stop:=f.graphEnd
		*capture=GraphCapture{Lines:append([]string(nil),f.rawGraph...),Start:stop.Add(-ranges[ri]),End:stop,Left:left,Demo:demo,Note:f.Style,Points:exportPoints(f.curves,stop.Add(-ranges[ri]),stop)}
	}
	for len(lines)<height-2 {lines=append(lines,"")}
	mode:="Dashboard";if classic{mode="Classic"}
	if f.Style=="classic"&&!classic{mode="Dashboard (compact)"}
	mark:=func(bit int) string {if periods&bit!=0{return "*"};return ""}
	footer:=fmt.Sprintf(" [1] 5h%s [2] 7d%s [3] AGY [d] %s [t] range [v] mode [h/l] pan [0] live [e] export [r] refresh [q] quit",mark(1),mark(2),mode)
	status:=" next "+countdown(s.Next)
	if s.Busy {status=" collecting..."}
	if notice!=""{status=notice}
	lines=append(lines,dim+clip(status,width-1)+reset,dim+clip(footer,width-1)+reset)
	return strings.Join(lines,"\r\n")
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "web" {
		if e := webMode(os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "claude-hook" {
		claudeHook()
		return
	}
	demo := flag.Bool("demo", false, "synthetic sample data; never saved")
	interval := flag.Duration("interval", 60*time.Second, "refresh interval (local min 30s, API min 5s)")
	api := flag.String("api", "", "read-only quota web server URL (remote mode)")
	style:=flag.String("style","classic","terminal layout: classic or dashboard")
	flag.Bool("no-tokens", false, "deprecated; local token totals unavailable")
	once := flag.Bool("once", false, "print one snapshot without interactive TUI")
	base, _ := os.UserConfigDir()
	path := flag.String("history", filepath.Join(base, "quota-tui", "native-history.json"), "history path (empty disables persistence)")
	flag.Parse()
	if *style!="classic"&&*style!="dashboard" {fmt.Fprintln(os.Stderr,"--style must be classic or dashboard");os.Exit(2)}
	classic:=*style=="classic"
	minimum := 30*time.Second
	if *api != "" {
		minimum = 5*time.Second
	}
	if *interval < minimum {
		fmt.Fprintf(os.Stderr, "interval must be at least %s\n", minimum)
		os.Exit(2)
	}
	var remote *remoteClient
	if *api != "" {
		if *demo {
			fmt.Fprintln(os.Stderr,"--api cannot be combined with --demo")
			os.Exit(2)
		}
		var err error
		remote,err = newRemoteClient(*api,os.Getenv("QUOTA_WEB_TOKEN"))
		if err != nil {
			fmt.Fprintln(os.Stderr,err)
			os.Exit(2)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), platformSignals()...)
	defer stop()
	m := &Monitor{path: *path, interval: *interval, demo: *demo, remote:remote, refresh: make(chan struct{}, 1), s: Snapshot{H: History{}, Remote:remote!=nil}}
	if *demo {
		seedDemo(&m.s)
	} else if remote == nil && *path != "" {
		m.s.H = load(*path)
	}
	if *once {
		if *demo {
			fmt.Println(renderShared(m.s,100,40,3,0,1,true,true,classic,time.Time{},"",nil))
			return
		}
		go m.loop(ctx)
		for {
			time.Sleep(100 * time.Millisecond)
			s := m.snapshot()
			if !s.Busy && !s.Next.IsZero() {
				fmt.Println(renderShared(s,100,40,3,0,0,true,s.RemoteDemo,classic,time.Time{},"",nil))
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
	}
	tty, e := openTerminal()
	if e != nil {
		fmt.Fprintln(os.Stderr, "interactive terminal unavailable; use --once:", e)
		os.Exit(1)
	}
	defer tty.Close()
	fmt.Fprint(tty, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(tty, reset+"\x1b[?25h\x1b[?1049l")
	keys := make(chan byte, 16)
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		b := make([]byte, 1)
		for {
			if _, e := tty.Read(b); e != nil {
				return
			}
			select {
			case keys <- b[0]:
			case <-ctx.Done():
				return
			}
		}
	}()
	go m.loop(ctx)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	periods, group, ri := 3, 0, 0
	var graphEnd time.Time
	notice := ""
	esc := 0
	left := true
	w, h := tty.Size()
	var displayed GraphCapture
	draw := func() {
		s := m.snapshot()
		if n:=len(agyGroups(s.P[2]));n>0 {group%=n} else {group=0}
		fmt.Fprint(tty, "\x1b[H\x1b[2J"+renderShared(s,w,h,periods,group,ri,left,*demo||s.RemoteDemo,classic,graphEnd,notice,&displayed))
	}
	draw()
	for {
		select {
		case <-ctx.Done():
			return
		case <-inputDone:
			return
		case <-tick.C:
			w, h = tty.Size()
		case k := <-keys:
			if esc == 1 {
				if k == '[' {
					esc = 2
					continue
				}
				esc = 0
				continue
			}
			if esc == 2 {
				esc = 0
				switch k {
				case 'D':
					k = 'h'
				case 'C':
					k = 'l'
				default:
					continue
				}
			}
			if k == 27 {
				esc = 1
				continue
			}
			notice = ""
			switch k {
			case 'h', 'H', 'l', 'L':
				graphEnd = pan(graphEnd, time.Now(), ranges[ri], k == 'h' || k == 'H')
			case '0':
				graphEnd = time.Time{}
			case 'e', 'E':
				dest, err := exportCapture(displayed)
				if err != nil {
					notice = "Export failed: " + safe(err.Error())
				} else {
					notice = "Exported " + dest
				}

			case 'q', 'Q', 3:
				return
			case '1','2':
				periods ^= int(k-'0')
			case '3','g','G':
				if n:=len(agyGroups(m.snapshot().P[2]));n>0 {group=(group+1)%n}
			case 'd','D':
				classic=!classic
			case 't', 'T':
				ri = (ri + 1) % len(ranges)
				if !graphEnd.IsZero() {
					graphEnd = clampEnd(graphEnd, time.Now(), ranges[ri])
				}
			case 'v', 'V':
				left = !left
			case 'r', 'R':
				select {
				case m.refresh <- struct{}{}:
				default:
				}
			}
		}
		draw()
	}
}
