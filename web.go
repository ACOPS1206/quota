package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed web.html
var webHTML []byte

type viewOptions struct {
	classic bool
	periods, group int
	legacy bool
	cols, rows, provider, window, span int
	remaining                          bool
	end                                time.Time
}
type frameResponse struct {
	Style string `json:"style"`
	rawLines, rawGraph []string
	curves []series
	graphEnd time.Time
	Periods int `json:"periods"`
	Group int `json:"group"`
	Groups int `json:"groups"`
	Lines  [][]textRun `json:"lines"`
	Graph  [][]textRun `json:"graph"`
	Layout string      `json:"layout"`
	End    int64       `json:"end"`
	Live   bool        `json:"live"`
	Window int         `json:"window"`
	Demo   bool        `json:"demo"`
	Busy   bool        `json:"collecting"`
	Next   int64       `json:"next_refresh"`
}

func queryInt(r *http.Request, k string, def, lo, hi int) int {
	n, e := strconv.Atoi(r.URL.Query().Get(k))
	if e != nil {
		return def
	}
	return max(lo, min(hi, n))
}
func options(r *http.Request) viewOptions {
	v := viewOptions{cols: queryInt(r, "cols", 48, 32, 180), rows: queryInt(r, "rows", 36, 16, 100), provider: queryInt(r, "provider", 0, 0, 2), window: queryInt(r, "window", 0, 0, 100), span: queryInt(r, "range", 0, 0, 3), remaining: r.URL.Query().Get("mode") != "used"}
	q := r.URL.Query()
	v.classic = q.Get("style") == "classic"
	v.periods = queryInt(r,"periods",3,0,3)
	v.group = queryInt(r,"group",0,0,10000)
	v.legacy = !q.Has("periods") && (q.Has("provider") || q.Has("window"))
	if n, e := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64); e == nil && n > 0 {
		v.end = clampEnd(time.Unix(n, 0), time.Now(), ranges[v.span])
	}
	return v
}
func cellLen(s string) int {
	n := 0
	for _, r := range runs(s) {
		n += utf8.RuneCountInString(r.Text)
	}
	return n
}
func cellPad(s string, n int) string { return s + strings.Repeat(" ", max(0, n-cellLen(s))) }
func frameBox(title string, content []string, w int) []string {
	d := dim
	title = " " + clip(title, w-4) + " "
	a := []string{d + "╭─" + reset + title + d + strings.Repeat("─", max(0, w-3-cellLen(title))) + "╮" + reset}
	for _, s := range content {
		a = append(a, d+"│"+reset+cellPad(s, w-2)+d+"│"+reset)
	}
	return append(a, d+"╰"+strings.Repeat("─", w-2)+"╯"+reset)
}
func webFrame(s Snapshot, v viewOptions, demo bool) frameResponse {
	now := time.Now()
	if len(s.P[v.provider].Windows) == 0 {
		v.window = 0
	} else {
		v.window = v.window % len(s.P[v.provider].Windows)
	}
	groups := agyGroups(s.P[2])
	group := ""
	if len(groups)>0 { v.group %= len(groups); group=groups[v.group] } else { v.group=0 }
	end := v.end
	if end.IsZero() {
		end = now
	}
	wide := !v.classic && v.cols >= 74 && v.cols >= v.rows*2
	lw, gw := v.cols, v.cols
	if wide {
		lw = max(34, min(48, v.cols*2/5))
		gw = v.cols - lw - 1
	}
	mode := "LEFT"
	if !v.remaining {
		mode = "USED"
	}
	var lhs []string
	var total float64
	count := 0
	// The summary is strictly an equal-weight mean of three matching, known
	// five-hour windows. Never average stale or model-specific unknown buckets.
	for i, p := range s.P {
		if p.State == "STALE" || p.State == "ERROR" || p.State == "WAIT" {
			continue
		}
		if w := periodWindow(p,i,300,group); w != nil && w.Used != nil && *w.Used >= 0 && *w.Used <= 100 {
			total += display(*w.Used,v.remaining)
			count++
		}
	}
	avg := "--"
	if count == 3 {
		avg = fmt.Sprintf("%.1f%%", total/3)
	}
	if v.classic {
		lhs = append(lhs, dim+" 5h mean (3) "+avg+reset)
	} else {
		lhs = append(lhs, frameBox("󰄨 OVERVIEW", []string{" 5h mean (3) " + avg, dim + " 󰒋 Unified API · " + mode + reset}, lw)...)
	}
	for i, p := range s.P {
		state := p.State
		if state == "" {
			state = "WAIT"
		}
		title := []string{"󰧑 CLAUDE", " CODEX", "󰊭 ANTIGRAVITY"}[i]
		if v.legacy && i == v.provider {
			title = "› " + title
		}
		body := []string{colors[i] + " " + clip(state, 12) + reset}
		if len(p.Windows) == 0 {
			body = append(body, " "+clip(p.Error, lw-4))
		}
		windows:=p.Windows
		if !v.legacy && i==2 && group!="" {
			windows=nil
			for _,minutes:=range []int{300,10080} {
				if w:=periodWindow(p,i,minutes,group);w!=nil {windows=append(windows,*w)}
			}
		}
		start := 0
		if v.legacy && i == v.provider && v.window >= 2 {
			start = v.window - 1
		}
		if v.classic {
			lhs = append(lhs, colors[i]+bold+" "+names[i]+reset+"  "+clip(state,12))
			if len(windows)==0 {
				lhs=append(lhs,dim+"  "+clip(p.Error,lw-2)+reset)
			}
			for j:=start;j<len(windows)&&j<start+2;j++ {
				x:=windows[j]
				label:=x.Label
				if x.Minutes==300 {label="5h"} else if x.Minutes==10080 {label="7d"}
				mark:=" "
				if (x.Minutes==300 && v.periods&1!=0)||(x.Minutes==10080 && v.periods&2!=0) {mark="›"}
				labelW:=min(17,max(4,lw/5))
				barW:=min(40,max(4,lw-labelW-20))
				line:=" "+mark+" "+pad(label,labelW)+" "+bar(x,v.remaining,barW,colors[i])+" "+value(x,v.remaining)
				if lw>=45 {line+=" "+dim+countdown(x.Reset)+reset}
				lhs=append(lhs,line)
			}
			continue
		}
		for j := start; j < len(windows) && j < start+2; j++ {
			w := windows[j]
			mark := " "
			if (v.legacy && i == v.provider && j == v.window) || (!v.legacy && ((w.Minutes==300 && v.periods&1!=0)||(w.Minutes==10080 && v.periods&2!=0))) {
				mark = "›"
			}
			label := pad(w.Label, lw-15)
			body = append(body, mark+" "+label+dim+" 󰑐 "+countdown(w.Reset)+reset)
			n := max(6, lw-14)
			body = append(body, " "+bar(w, v.remaining, n, colors[i])+" "+value(w, v.remaining))
		}
		lhs = append(lhs, frameBox(title, body, lw)...)
	}
	plotWidth := gw - 8
	if v.classic {plotWidth=gw-6}
	plotHeight := max(6, min(22, v.rows-12))
	if !wide {
		plotHeight = max(8, min(18, v.rows/2))
	}
	graph := []string{bold + " " + rangeNames[v.span] + " / " + mode + reset}
	var rows []string
	var graphCurves []series
	if v.legacy {
		note, curves, extra := comparison(s,v.provider,v.window,end,ranges[v.span])
		graph=append(graph,dim+" "+clip(note,gw-4)+reset)
		if extra!="" {graph=append(graph,dim+" "+clip(extra,gw-4)+reset)}
		graph=append(graph,colors[0]+" C Claude "+reset+colors[1]+" X Codex"+reset,colors[2]+" A AGY "+reset+"\x1b[38;5;220m M Mean(3) "+reset+"rotate overlap")
		graphCurves=curves
		rows=overlay(curves,end,ranges[v.span],plotWidth,plotHeight,v.remaining)
	} else {
		graph=append(graph,dim+" "+[]string{"No periods selected","5h limit","7d limit","5h + 7d limits"}[v.periods]+reset)
		if group!="" {graph=append(graph,dim+" "+clip("AGY: "+safe(group),gw-4)+reset)}
		graph=append(graph,colors[0]+" Claude "+reset+colors[1]+" Codex "+reset+colors[2]+" AGY"+reset)
		if v.periods&1!=0 {graph=append(graph," · 5h: C X A M")}
		if v.periods&2!=0 {graph=append(graph," · 7d: dotted")}
		graph=append(graph,"\x1b[38;5;220m Mean(3)"+reset+" / rotate overlap")
		graphCurves=periodComparison(s,v.periods,group,end,ranges[v.span])
		rows=overlayStyled(graphCurves,end,ranges[v.span],plotWidth,plotHeight,v.remaining,true)
	}
	if v.classic {
		graph = []string{bold+" "+rangeNames[v.span]+" / "+mode+" / "+[]string{"OFF","5h","7d","5h + 7d"}[v.periods]+reset,
			colors[0]+" C Claude "+reset+colors[1]+" X Codex "+reset+colors[2]+" A AGY"+reset,
			" · 7d / C X A 5h / "+ "\x1b[38;5;220m M mean"+reset}
		if group!="" && gw>=45 {graph=append(graph,dim+" "+clip("AGY: "+safe(group),gw-2)+reset)}
		plotHeight=max(3,min(22,v.rows-len(lhs)-len(graph)-6))
		rows=overlayStyled(graphCurves,end,ranges[v.span],plotWidth,plotHeight,v.remaining,!v.legacy)
	} else if wide {
		// Reserve the graph legend, axes and frame so a normal desktop
		// terminal can actually switch to Dashboard without falling back.
		plotHeight=max(3,min(plotHeight,v.rows-len(graph)-6))
		rows=overlayStyled(graphCurves,end,ranges[v.span],plotWidth,plotHeight,v.remaining,!v.legacy)
	}
	for i,row:=range rows {
		label := fmt.Sprintf("%3d", int(math.Round(100-float64(i)*100/float64(plotHeight-1))))
		graph = append(graph, dim+label+" │"+reset+row)
	}
	graph = append(graph, dim+"    └"+strings.Repeat("─", plotWidth)+reset)
	startLabel := end.Add(-ranges[v.span]).Format("01-02 15:04")
	endLabel := "now"
	if !v.end.IsZero() {
		endLabel = end.Format("01-02 15:04")
	}
	graph = append(graph, dim+"     "+pad(startLabel, plotWidth-len(endLabel))+endLabel+reset)
	rhs := frameBox("󰄨 QUOTA HISTORY", graph, gw)
	style:="dashboard"
	if v.classic {rhs=graph;style="classic"}
	layout := "portrait"
	lines := []string{}
	if wide {
		layout = "landscape"
		for i := 0; i < max(len(lhs), len(rhs)); i++ {
			l, r := "", ""
			if i < len(lhs) {
				l = lhs[i]
			}
			if i < len(rhs) {
				r = rhs[i]
			}
			lines = append(lines, cellPad(l, lw)+" "+r)
		}
	} else {
		if v.classic {lines=append(append(append([]string{},lhs...),dim+strings.Repeat("─",v.cols-1)+reset),rhs...)} else {lines=append(lhs,rhs...)}
	}
	state := "LIVE"
	if !v.end.IsZero() {
		state = "HISTORY"
	}
	if demo {
		state = "DEMO / " + state
	}
	if s.Remote {state="API / "+state}
	header:=bold+"  quota_ "+reset+dim+" / "+state+reset
	if v.classic {header=bold+" quota_ "+reset+dim+" AI USAGE / "+state+" / "+mode+reset}
	if cellLen(header)>v.cols {header=bold+" quota_ "+reset+dim+" / "+state+reset}
	lines = append([]string{header, dim + strings.Repeat("─", v.cols) + reset}, lines...)
	convert := func(a []string) [][]textRun {
		out := make([][]textRun, 0, len(a))
		for _, l := range a {
			out = append(out, runs(l))
		}
		return out
	}
	next := int64(0)
	if !s.Next.IsZero() {
		next = s.Next.Unix()
	}
	return frameResponse{Style:style,rawLines:lines,rawGraph:rhs,curves:graphCurves,graphEnd:end,Periods:v.periods,Group:v.group,Groups:len(groups),Lines:convert(lines),Graph:convert(rhs),Layout:layout,End:end.Unix(),Live:v.end.IsZero(),Window:v.window,Demo:demo,Busy:s.Busy,Next:next}
}

// privateIPv4 accepts only explicit RFC 1918 IPv4 literals.
func privateIPv4(host string) net.IP {
	ip := net.ParseIP(host)
	if ip == nil || strings.Contains(host, ":") || ip.To4() == nil || !ip.IsPrivate() {
		return nil
	}
	return ip.To4()
}

func validateWebAccess(host, token string, noAuth bool) (local bool, lanIP net.IP, err error) {
	ip := net.ParseIP(host)
	local = host == "localhost" || (ip != nil && ip.IsLoopback())
	if noAuth {
		lanIP = privateIPv4(host)
		if lanIP == nil {
			return local, nil, fmt.Errorf("--no-auth requires an explicit private IPv4 listen address")
		}
		if token != "" {
			return local, nil, fmt.Errorf("--no-auth conflicts with QUOTA_WEB_TOKEN; unset the variable first")
		}
	} else if !local && len(token) < 16 {
		return local, nil, fmt.Errorf("non-loopback bind requires QUOTA_WEB_TOKEN of at least 16 characters")
	}
	return local, lanIP, nil
}

func webAuth(token string, lanIP net.IP, next http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		if lanIP != nil {
			// Use the actual TCP peer, never spoofable forwarding headers.
			peer, _, err := net.SplitHostPort(r.RemoteAddr)
			host := r.Host
			if h, _, e := net.SplitHostPort(host); e == nil {
				host = h
			}
			if err != nil || privateIPv4(peer) == nil || !lanIP.Equal(privateIPv4(host)) {
				http.Error(w, "Private network access only", http.StatusForbidden)
				return
			}
		} else if token != "" {
			candidate := ""
			if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				candidate = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			if u, p, ok := r.BasicAuth(); ok && u == "quota" {
				candidate = p
			}
			actual := sha256.Sum256([]byte(candidate))
			if subtle.ConstantTimeCompare(expected[:], actual[:]) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="quota_", charset="UTF-8"`)
				http.Error(w, "Unauthorized", 401)
				return
			}
		} else {
			host := r.Host
			if h, _, e := net.SplitHostPort(host); e == nil {
				host = h
			}
			ip := net.ParseIP(strings.Trim(host, "[]"))
			if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
				http.Error(w, "Local access only", 403)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", 405)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func webHandler(m *Monitor, demo bool, token, font string, lanIP net.IP) http.Handler {
	mux := http.NewServeMux()
	jsonOut := func(w http.ResponseWriter, x any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(x)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(webHTML)
	})
	mux.HandleFunc("/font.woff2", func(w http.ResponseWriter, r *http.Request) {
		if font == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "font/woff2")
		http.ServeFile(w, r, font)
	})
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, map[string]any{"status": "ok", "demo": demo}) })
	quota := func(w http.ResponseWriter, r *http.Request) {
		s := m.snapshot()
		type win struct {
			ID            string    `json:"id"`
			Label         string    `json:"label"`
			WindowMinutes int       `json:"window_minutes"`
			Remaining     *float64  `json:"remaining_percent"`
			Reset         time.Time `json:"reset_at"`
		}
		type provider struct {
			ID       string    `json:"id"`
			State    string    `json:"state"`
			Error string `json:"error,omitempty"`
			Observed time.Time `json:"observed_at"`
			Windows  []win     `json:"windows"`
		}
		ps := []provider{}
		for i, p := range s.P {
			a := provider{ids[i], p.State, p.Error, p.Measured, []win{}}
			for _, x := range p.Windows {
				var rem *float64
				if x.Used != nil {
					rem = pct(100 - *x.Used)
				}
				a.Windows = append(a.Windows, win{x.ID, x.Label, x.Minutes, rem, x.Reset})
			}
			ps = append(ps, a)
		}
		jsonOut(w, map[string]any{"demo": demo, "providers": ps, "collecting": s.Busy, "next_refresh": s.Next})
	}
	mux.HandleFunc("/v1/quota", quota)
	mux.HandleFunc("/v1/providers", quota)
	mux.HandleFunc("/v1/history", func(w http.ResponseWriter, r *http.Request) {
		s := m.snapshot()
		v := options(r)
		end := v.end
		if end.IsZero() {
			end = time.Now()
		}
		start := end.Add(-ranges[v.span])
		h := History{}
		for k, a := range s.H {
			for _, x := range a {
				if !x.At.Before(start) && !x.At.After(end) {
					h[k] = append(h[k], x)
				}
			}
		}
		jsonOut(w, map[string]any{"demo": demo, "start": start, "end": end, "series": h})
	})
	mux.HandleFunc("/v1/frame", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, webFrame(m.snapshot(), options(r), demo)) })
	return webAuth(token, lanIP, mux)
}
func webMode(args []string) error {
	f := flag.NewFlagSet("web", flag.ContinueOnError)
	listen := f.String("listen", "127.0.0.1:8787", "listen address")
	noAuth := f.Bool("no-auth", false, "allow unauthenticated private IPv4 access (explicit private bind required)")
	demo := f.Bool("demo", false, "synthetic demo; no collection")
	interval := f.Duration("interval", 60*time.Second, "collector refresh interval")
	font := f.String("font", "", "optional local Nerd Font Mono WOFF2 file")
	base, _ := os.UserConfigDir()
	path := f.String("history", filepath.Join(base, "quota-tui", "native-history.json"), "history path")
	cert := f.String("tls-cert", "", "TLS certificate")
	key := f.String("tls-key", "", "TLS private key")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *interval < 30*time.Second {
		return fmt.Errorf("interval must be at least 30s")
	}
	if (*cert == "") != (*key == "") {
		return fmt.Errorf("set both TLS certificate and key")
	}
	token := os.Getenv("QUOTA_WEB_TOKEN")
	host, _, e := net.SplitHostPort(*listen)
	if e != nil {
		return e
	}
	local, lanIP, e := validateWebAccess(host, token, *noAuth)
	if e != nil {
		return e
	}
	if *font != "" {
		st, e := os.Stat(*font)
		if e != nil {
			return e
		}
		if !st.Mode().IsRegular() || strings.ToLower(filepath.Ext(*font)) != ".woff2" {
			return fmt.Errorf("font must be a regular WOFF2 file")
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), platformSignals()...)
	defer stop()
	m := &Monitor{path: *path, interval: *interval, demo: *demo, refresh: make(chan struct{}, 1), s: Snapshot{H: History{}}}
	if *demo {
		seedDemo(&m.s)
	} else if *path != "" {
		m.s.H = load(*path)
	}
	ln, e := net.Listen("tcp", *listen)
	if e != nil {
		return e
	}
	defer ln.Close()
	go m.loop(ctx)
	srv := &http.Server{Handler: webHandler(m, *demo, token, *font, lanIP), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	scheme := "http"
	if *cert != "" {
		scheme = "https"
	}
	fmt.Printf("quota_ web: %s://%s\n", scheme, ln.Addr())
	if *noAuth {
		fmt.Fprintln(os.Stderr, "WARNING: authentication disabled; private IPv4 peers can read quota data. Do not forward or proxy this port to untrusted networks.")
	}
	if !local && *cert == "" && !*noAuth {
		fmt.Fprintln(os.Stderr, "Use an encrypted VPN or HTTPS reverse proxy. HTTP does not protect credentials.")
	}
	if *cert != "" {
		e = srv.ServeTLS(ln, *cert, *key)
	} else {
		e = srv.Serve(ln)
	}
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
