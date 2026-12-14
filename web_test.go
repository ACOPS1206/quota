package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWebFrameResponsive(t *testing.T) {
	s := Snapshot{H: History{}}
	seedDemo(&s)
	for _, x := range []struct {
		cols, rows int
		layout     string
	}{{32, 50, "portrait"}, {46, 40, "portrait"}, {74, 22, "landscape"}, {120, 40, "landscape"}, {180, 100, "portrait"}} {
		v := viewOptions{cols: x.cols, rows: x.rows, remaining: true}
		f := webFrame(s, v, true)
		if f.Layout != x.layout || len(f.Graph) == 0 || !f.Demo {
			t.Fatal(x, f.Layout)
		}
		for _, line := range f.Lines {
			n := 0
			for _, r := range line {
				n += len([]rune(r.Text))
			}
			if n > x.cols {
				t.Fatalf("layout %dx%d width=%d", x.cols, x.rows, n)
			}
		}
	}
}
func TestWebAPI(t *testing.T) {
	m := &Monitor{s: Snapshot{H: History{}}}
	seedDemo(&m.s)
	h := webHandler(m, true, "test-password-123456", "", nil)
	for _, path := range []string{"/", "/v1/quota", "/v1/providers", "/v1/history", "/v1/frame?cols=42&rows=40", "/v1/health"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal(path, w.Code)
		}
		r.Header.Set("Authorization", "Bearer test-password-123456")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if path != "/" && !json.Valid(w.Body.Bytes()) {
			t.Fatal(path, "invalid JSON")
		}
	}
	r := httptest.NewRequest("POST", "/v1/quota", strings.NewReader("{}"))
	r.SetBasicAuth("quota", "test-password-123456")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal(w.Code)
	}
	h = webHandler(m, true, "", "", nil)
	r = httptest.NewRequest("GET", "http://bad.example/v1/quota", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r = httptest.NewRequest("GET", "http://localhost:8787/v1/quota", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
}
func TestWebPan(t *testing.T) {
	s := Snapshot{H: History{}}
	seedDemo(&s)
	end := time.Now().Add(-20 * time.Minute).Truncate(time.Second)
	f := webFrame(s, viewOptions{cols: 40, rows: 40, remaining: true, end: end}, true)
	if f.Live || f.End != end.Unix() {
		t.Fatal(f.End)
	}
}
func TestWebUnsafeBind(t *testing.T) {
	t.Setenv("QUOTA_WEB_TOKEN", "")
	if e := webMode([]string{"--listen", "0.0.0.0:8787", "--demo"}); e == nil {
		t.Fatal("unsafe bind accepted")
	}
	_ = os.Getenv("QUOTA_WEB_TOKEN")
}

func TestWebAccessConfig(t *testing.T) {
	for _, tc := range []struct {
		host, token             string
		noAuth, wantOK, wantLAN bool
	}{
		{"127.0.0.1", "", false, true, false},
		{"localhost", "", false, true, false},
		{"192.168.219.101", "", false, false, false},
		{"192.168.219.101", "0123456789abcdef", false, true, false},
		{"0.0.0.0", "0123456789abcdef", false, true, false},
		{"192.168.219.101", "", true, true, true},
		{"10.66.66.100", "", true, true, true},
		{"172.16.0.2", "", true, true, true},
		{"192.168.219.101", "0123456789abcdef", true, false, false},
		{"0.0.0.0", "", true, false, false},
		{"", "", true, false, false},
		{"8.8.8.8", "", true, false, false},
		{"100.64.0.2", "", true, false, false},
		{"169.254.1.2", "", true, false, false},
		{"127.0.0.1", "", true, false, false},
		{"::", "", true, false, false},
		{"fd00::1", "", true, false, false},
		{"lan.example", "", true, false, false},
	} {
		_, ip, err := validateWebAccess(tc.host, tc.token, tc.noAuth)
		if (err == nil) != tc.wantOK || (ip != nil) != tc.wantLAN {
			t.Errorf("host=%q no-auth=%v: ip=%v err=%v", tc.host, tc.noAuth, ip, err)
		}
	}
}

func TestWebNoAuthLAN(t *testing.T) {
	m := &Monitor{s: Snapshot{H: History{}}}
	seedDemo(&m.s)
	h := webHandler(m, true, "", "", net.ParseIP("192.168.219.101"))
	for _, path := range []string{"/", "/v1/quota", "/v1/providers", "/v1/history", "/v1/frame", "/v1/health"} {
		r := httptest.NewRequest("GET", "http://192.168.219.101:8787"+path, nil)
		r.RemoteAddr = "192.168.219.42:12345"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	for _, tc := range []struct {
		method, host, peer string
		want               int
	}{
		{"GET", "192.168.219.101:8787", "8.8.8.8:12345", 403},
		{"GET", "192.168.219.101:8787", "[2001:db8::1]:12345", 403},
		{"GET", "evil.example", "192.168.219.42:12345", 403},
		{"GET", "192.168.219.102:8787", "192.168.219.42:12345", 403},
		{"GET", "192.168.219.101:8787", "invalid", 403},
		{"POST", "192.168.219.101:8787", "192.168.219.42:12345", 405},
		{"HEAD", "192.168.219.101:8787", "192.168.219.42:12345", 200},
	} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+"/v1/health", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-For", "192.168.219.42")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}

func TestWebFrameCollectionStatus(t *testing.T) {
	s := Snapshot{H: History{}, Busy: true, Next: time.Now().Add(time.Minute)}
	seedDemo(&s)
	f := webFrame(s, viewOptions{cols: 42, rows: 40, remaining: true}, true)
	if !f.Busy || f.Next != s.Next.Unix() {
		t.Fatal(f.Busy, f.Next)
	}
	s.Busy = false
	s.Next = time.Time{}
	f = webFrame(s, viewOptions{cols: 42, rows: 40, remaining: true}, true)
	if f.Busy || f.Next != 0 {
		t.Fatal(f.Busy, f.Next)
	}
}

func TestClassicLayout(t *testing.T) {
	s:=Snapshot{H:History{}}
	seedDemo(&s)
	v:=viewOptions{cols:80,rows:40,periods:3,remaining:true,classic:true}
	f:=webFrame(s,v,true)
	if f.Style!="classic"||f.Layout!="portrait"||len(f.rawGraph)==0||len(f.curves)==0{t.Fatal(f.Style,f.Layout)}
	if strings.Contains(plainGraph(f.rawLines),"╭"){t.Fatal("classic has boxes")}
	v.classic=false
	g:=webFrame(s,v,true)
	if g.Style!="dashboard"||!strings.Contains(plainGraph(g.rawLines),"╭"){t.Fatal(g.Style)}
	var c GraphCapture
	frame:=renderShared(s,120,30,3,0,0,true,true,true,time.Time{},"",&c)
	if len(c.Lines)==0||!strings.Contains(frame,strings.Join(c.Lines,"\r\n")){t.Fatal("capture not displayed")}
}

func TestSharedDashboardFitsDesktop(t *testing.T) {
	s:=Snapshot{H:History{}}
	seedDemo(&s)
	var c GraphCapture
	frame:=renderShared(s,120,30,3,0,0,true,true,false,time.Time{},"",&c)
	if c.Note!="dashboard"||!strings.Contains(frame,"╭")||len(strings.Split(frame,"\r\n"))!=30{t.Fatal(c.Note,frame)}
}

func TestOriginalV2GraphGeometry(t *testing.T) {
	s:=Snapshot{H:History{}}
	seedDemo(&s)
	v:=viewOptions{cols:120,rows:28,periods:3,remaining:true,classic:true}
	f:=webFrame(s,v,true)
	if len(f.rawGraph)!=14 {t.Fatalf("expected heading, legend, ten rows and two axes: %d\n%s",len(f.rawGraph),plainGraph(f.rawGraph))}
	if !strings.Contains(plainGraph(f.rawGraph[:2]),"C Claude  X Codex  A Antigravity  M Mean(3)") {t.Fatal(plainGraph(f.rawGraph[:2]))}
	for i,want:=range []string{"100"," 89"," 78"," 67"," 56"," 44"," 33"," 22"," 11","  0"} {
		if !strings.HasPrefix(plainGraph(f.rawGraph[2+i:3+i]),want+" │") {t.Fatal(i,plainGraph(f.rawGraph[2+i:3+i]))}
	}
	if cellLen(f.rawGraph[12])!=117 || !strings.Contains(plainGraph(f.rawGraph[13:]),"-1h") || !strings.HasSuffix(strings.TrimSpace(plainGraph(f.rawGraph[13:])),"now") {t.Fatal(plainGraph(f.rawGraph[12:]))}
	if colors[0]!="\x1b[38;5;216m"||colors[1]!="\x1b[38;5;121m"||colors[2]!="\x1b[38;5;111m" {t.Fatal(colors)}
	for _,want:=range []string{"Session","Weekly"} {
		if !strings.Contains(plainGraph(f.rawLines),want){t.Fatal(want)}
	}
	v.end=time.Now().Add(-time.Hour).Truncate(time.Second)
	f=webFrame(s,v,true)
	if !strings.Contains(plainGraph(f.rawGraph),v.end.Local().Format("01-02 15:04")){t.Fatal("panned dates lost")}
	for _,width:=range []int{32,39,46,120}{
		for _,mask:=range []int{0,1,2,3}{
			v:=viewOptions{cols:width,rows:40,periods:mask,remaining:true}
			f:=webFrame(s,v,true)
			for _,line:=range f.rawLines {if cellLen(line)>width{t.Fatalf("width=%d mask=%d line=%q",width,mask,plainGraph([]string{line}))}}
		}
	}
}

func TestLandscapeGraphBottomAlignment(t *testing.T) {
	s := Snapshot{H: History{}}
	seedDemo(&s)
	for _, size := range [][2]int{{74, 16}, {90, 24}, {120, 28}, {150, 30}} {
		for _, mask := range []int{0, 1, 2, 3} {
			v := viewOptions{cols: size[0], rows: size[1], periods: mask, remaining: true}
			f := webFrame(s, v, true)
			if f.Layout != "landscape" {
				t.Fatalf("expected landscape for %v", size)
			}
			if len(f.rawLines) != len(f.rawGraph)+2 {
				t.Fatalf("graph bottom does not match panels: %v mask=%d lines=%d graph=%d", size, mask, len(f.rawLines), len(f.rawGraph))
			}
			last := strings.TrimRight(plainGraph(f.rawLines[len(f.rawLines)-1:]), "\r\n")
			if strings.Count(last, "╰") != 2 || strings.Count(last, "╯") != 2 {
				t.Fatalf("expected two closing frame edges on same row: %q", last)
			}
		}
	}
}
