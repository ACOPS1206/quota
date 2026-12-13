package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Schema captured from Claude Code 2.1.332's actual /usage stream.
const claudeUsageFixture = `{"type":"system","subtype":"init"}
{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","group":"session","percent":9,"resets_at":"2026-12-13T15:40:00.422204+00:00","is_active":false},{"kind":"weekly_all","group":"weekly","percent":13,"resets_at":"2026-12-20T01:00:00.422221+00:00"}]}}}
{"type":"result","subtype":"success","local_command":"usage","is_error":false}`

func TestClaudeUsageSchema(t *testing.T) {
	s, err := parseClaudeUsage(strings.NewReader(claudeUsageFixture))
	if err != nil || s.Source != "cli /usage" || len(s.Buckets) != 2 {
		t.Fatal(s, err)
	}
	for i, want := range []float64{91, 87} {
		if *s.Buckets[i].Remaining != want || s.Buckets[i].Reset == 0 {
			t.Fatal(s.Buckets[i])
		}
	}
	for _, input := range []string{
		`{}`, `not JSON`,
		`{"type":"assistant","usage_report":{"rate_limits":null}}
{"type":"result","subtype":"success","local_command":"usage"}`,
		strings.ReplaceAll(claudeUsageFixture, `"success"`, `"error"`),
		strings.ReplaceAll(claudeUsageFixture, `"usage"`, `"other"`),
		strings.ReplaceAll(claudeUsageFixture, `2026-12-13T15:40:00.422204+00:00`, `bad`),
	} {
		if _, err := parseClaudeUsage(strings.NewReader(input)); err == nil {
			t.Fatal("accepted invalid stream")
		}
	}
}

func TestClaudeActualStatusLine(t *testing.T) {
	// Only version and rate_limits retained from a live PTY hook invocation.
	s, err := parseClaude([]byte(`{"version":"2.1.332","rate_limits":{"five_hour":{"used_percentage":9,"resets_at":1797176400},"seven_day":{"used_percentage":13,"resets_at":1797728400}}}`))
	if err != nil || len(s.Buckets) != 2 {
		t.Fatal(s, err)
	}
	for i, want := range []float64{91, 87} {
		if *s.Buckets[i].Remaining != want {
			t.Fatal(s.Buckets[i])
		}
	}
}

func TestClaudeUsageAbsentZeroScoped(t *testing.T) {
	input := `{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"weekly_scoped","percent":90},{"kind":"session","percent":0},{"kind":"weekly_all","percent":null}]}}}
{"type":"result","subtype":"success","local_command":"usage"}`
	s, err := parseClaudeUsage(strings.NewReader(input))
	if err != nil || len(s.Buckets) != 1 || *s.Buckets[0].Remaining != 100 || s.Buckets[0].Reset != 0 {
		t.Fatal(s, err)
	}
}

func TestClaudeFreshness(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		id   string
		age  time.Duration
		want bool
	}{
		{"claude", 3 * time.Minute, false}, {"claude", 16 * time.Minute, true},
		{"codex", 3 * time.Minute, true}, {"antigravity", 3 * time.Minute, true},
	} {
		if got := observationStale(tc.id, now.Add(-tc.age), time.Minute, now); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestClaudeLiveCollectionAndViews(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	t.Setenv("QUOTA_HOME", t.TempDir())
	t.Setenv("PATH", dir)
	// Start with no cache: both windows must come from the CLI, not recovery.
	fixture := strings.ReplaceAll(claudeUsageFixture, "2026-12-13T15:40:00.422204+00:00", time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	fixture = strings.ReplaceAll(fixture, "2026-12-20T01:00:00.422221+00:00", time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339))
	command := filepath.Join(dir, "claude")
	script := "#!/bin/sh\n" + fmt.Sprintf("printf '%%s\\n' '%s'\n", fixture)
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := nativeFetch(context.Background(), "claude")
	if err != nil || p.State != "OK" || len(p.Windows) != 2 {
		t.Fatal(p, err)
	}
	s := Snapshot{H: History{}}
	s.P[0] = p
	native := plainGraph([]string{render(s, 120, 40, 0, 0, 0, true, false)})
	f := webFrame(s, viewOptions{cols: 120, rows: 40, remaining: true}, false)
	var web strings.Builder
	for _, line := range f.Lines {
		for _, run := range line {
			web.WriteString(run.Text)
		}
		web.WriteByte('\n')
	}
	for _, want := range []string{"91.0%", "87.0%"} {
		if !strings.Contains(native, want) || !strings.Contains(web.String(), want) {
			t.Fatalf("missing %s in views\nnative: %s\nweb: %s", want, native, web.String())
		}
	}
	m := &Monitor{s: s}
	h := webHandler(m, false, "", "", nil)
	for _, path := range []string{"/v1/quota", "/v1/providers"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		var response struct {
			Providers []struct {
				Windows []struct {
					Remaining *float64  `json:"remaining_percent"`
					Reset     time.Time `json:"reset_at"`
				} `json:"windows"`
			} `json:"providers"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		for i, want := range []float64{91, 87} {
			got := response.Providers[0].Windows[i]
			if got.Remaining == nil || *got.Remaining != want || !got.Reset.Equal(p.Windows[i].Reset) {
				t.Fatal(got)
			}
		}
	}
	// Failure must retain the original observation time and disclose the fallback.
	if err := os.WriteFile(command, []byte("#!/bin/sh\necho secret-bearer >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	fallback, err := nativeFetch(context.Background(), "claude")
	if err != nil || fallback.State != "CACHED" || !fallback.Measured.Equal(p.Measured) || strings.Contains(fallback.Error, "secret") {
		t.Fatal(fallback, err)
	}
	for _, expiredReset := range []bool{false, true} {
		t.Setenv("QUOTA_HOME", t.TempDir())
		sample, err := parseClaude([]byte(`{"rate_limits":{"seven_day":{"used_percentage":13}}}`))
		if err != nil {
			t.Fatal(err)
		}
		if expiredReset {
			sample.Buckets[0].Reset = time.Now().Add(-time.Minute).Unix()
		} else {
			sample.At = time.Now().Add(-16 * time.Minute).Unix()
		}
		if err := store(sample); err != nil {
			t.Fatal(err)
		}
		got, err := nativeFetch(context.Background(), "claude")
		if err != nil || got.State != "STALE" || got.Windows[0].Used != nil || got.Windows[0].Reset.Unix() > 0 || got.Measured.Unix() != sample.At {
			t.Fatal("must not invent missing windows or refresh old observations", got, err)
		}
	}
}
