package main

import (
	"encoding/json"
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
	h := webHandler(m, true, "test-password-123456", "")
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
	h = webHandler(m, true, "", "")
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
