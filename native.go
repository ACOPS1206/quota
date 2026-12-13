package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Bucket struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Remaining    *float64 `json:"remaining_percent,omitempty"`
	Amount       *float64 `json:"remaining_amount,omitempty"`
	Reset        int64    `json:"reset_at,omitempty"`
	NativeWindow int64    `json:"window_minutes,omitempty"`
}
type Sample struct {
	Provider string   `json:"provider"`
	Source   string   `json:"source"`
	At       int64    `json:"observed_at"`
	Buckets  []Bucket `json:"buckets"`
}
type Result struct {
	Provider string  `json:"provider"`
	State    string  `json:"state"`
	Sample   *Sample `json:"sample,omitempty"`
	Error    string  `json:"error,omitempty"`
}

func pct(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
		return nil
	}
	return &v
}
func used(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	return pct(100 - *v)
}
func sample(p, s string, b []Bucket) (Sample, error) {
	if len(b) == 0 {
		return Sample{}, errors.New("no recognized quota fields")
	}
	return Sample{p, s, time.Now().Unix(), b}, nil
}
func parseClaude(b []byte) (Sample, error) {
	var d struct {
		Limits map[string]struct {
			Used  *float64 `json:"used_percentage"`
			Reset int64    `json:"resets_at"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(b, &d) != nil {
		return Sample{}, errors.New("invalid Claude JSON")
	}
	var bs []Bucket
	for _, k := range []string{"five_hour", "seven_day", "spend_limit"} {
		x := d.Limits[k]
		v := used(x.Used)
		if v == nil {
			continue
		}
		w := map[string]int64{"five_hour": 300, "seven_day": 10080}[k]
		bs = append(bs, Bucket{ID: k, Label: k, Remaining: v, Reset: x.Reset, NativeWindow: w})
	}
	return sample("claude", "statusline", bs)
}

// /usage has an independent subscription lookup; statusLine only exposes windows
// observed in response headers and can omit a window that /usage knows about.
// Read the structured twin, never scrape localized display text or read credentials.
func parseClaudeUsage(r io.Reader) (Sample, error) {
	sc := bufio.NewScanner(io.LimitReader(r, 4*1024*1024))
	sc.Buffer(make([]byte, 4096), 4*1024*1024)
	var bs []Bucket
	var success bool
	for sc.Scan() {
		var d struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Command string `json:"local_command"`
			IsError bool   `json:"is_error"`
			Report  *struct {
				Limits *struct {
					Rows []struct {
						Kind    string   `json:"kind"`
						Percent *float64 `json:"percent"`
						Reset   string   `json:"resets_at"`
					} `json:"limits"`
				} `json:"rate_limits"`
			} `json:"usage_report"`
		}
		if json.Unmarshal(sc.Bytes(), &d) != nil {
			return Sample{}, errors.New("invalid Claude usage stream")
		}
		if d.Type == "result" {
			success = d.Subtype == "success" && d.Command == "usage" && !d.IsError
		}
		if d.Type != "assistant" || d.Report == nil || d.Report.Limits == nil {
			continue
		}
		bs = nil
		for _, row := range d.Report.Limits.Rows {
			var id string
			var minutes int64
			switch row.Kind {
			case "session":
				id, minutes = "five_hour", 300
			case "weekly_all":
				id, minutes = "seven_day", 10080
			default:
				continue // Never mistake model-scoped limits for account totals.
			}
			v := used(row.Percent)
			if v == nil {
				continue
			}
			var reset int64
			if row.Reset != "" {
				t, err := time.Parse(time.RFC3339Nano, row.Reset)
				if err != nil {
					return Sample{}, errors.New("invalid Claude usage reset")
				}
				reset = t.Unix()
			}
			bs = append(bs, Bucket{ID: id, Label: id, Remaining: v, Reset: reset, NativeWindow: minutes})
		}
	}
	if sc.Err() != nil || !success {
		return Sample{}, errors.New("Claude usage report unavailable")
	}
	return sample("claude", "cli /usage", bs)
}

func claudeUsage(ctx context.Context) (Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := providerCommand(ctx, "claude", "-p", "/usage", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--setting-sources", "")
	cmd.Stderr = io.Discard
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Sample{}, errors.New("Claude usage command unavailable")
	}
	if err = cmd.Start(); err != nil {
		return Sample{}, errors.New("Claude usage command unavailable")
	}
	s, parseErr := parseClaudeUsage(out)
	if parseErr != nil {
		cancel()
	}
	err = cmd.Wait()
	if parseErr != nil || err != nil {
		return Sample{}, errors.New("Claude /usage collection failed; update CLI and check login")
	}
	return s, nil
}

type NativeWindow struct {
	Used    *float64 `json:"usedPercent"`
	Minutes int64    `json:"windowDurationMins"`
	Reset   int64    `json:"resetsAt"`
}
type Limit struct {
	ID        string        `json:"limitId"`
	Name      string        `json:"limitName"`
	Primary   *NativeWindow `json:"primary"`
	Secondary *NativeWindow `json:"secondary"`
}

func parseCodex(b []byte) (Sample, error) {
	var d struct {
		Limit  Limit            `json:"rateLimits"`
		Limits map[string]Limit `json:"rateLimitsByLimitId"`
	}
	if json.Unmarshal(b, &d) != nil {
		return Sample{}, errors.New("invalid Codex JSON")
	}
	if len(d.Limits) == 0 {
		k := d.Limit.ID
		if k == "" {
			k = "codex"
		}
		d.Limits = map[string]Limit{k: d.Limit}
	}
	keys := []string{}
	for k := range d.Limits {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var bs []Bucket
	for _, k := range keys {
		x := d.Limits[k]
		for _, a := range []struct {
			key string
			w   *NativeWindow
		}{{"primary", x.Primary}, {"secondary", x.Secondary}} {
			if a.w == nil {
				continue
			}
			v := used(a.w.Used)
			if v == nil {
				continue
			}
			label := x.Name
			if label == "" {
				label = k
			}
			bs = append(bs, Bucket{ID: k + "/" + a.key, Label: label + " " + a.key, Remaining: v, Reset: a.w.Reset, NativeWindow: a.w.Minutes})
		}
	}
	return sample("codex", "app-server", bs)
}
func parseAgy(b []byte) (Sample, error) {
	type AB struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Fraction     *float64 `json:"remaining_fraction"`
		Amount       *float64 `json:"remaining_amount"`
		Reset        string   `json:"reset_time"`
		Disabled     bool     `json:"disabled"`
		NativeWindow string   `json:"window"`
	}
	type G struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Buckets []AB   `json:"buckets"`
	}
	var d struct {
		Status  string `json:"status"`
		Command struct {
			Data struct {
				Groups []G `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(b, &d) != nil {
		return Sample{}, errors.New("invalid agy JSON")
	}
	if d.Status != "" && d.Status != "SUCCESS" {
		return Sample{}, errors.New("agy usage failed")
	}
	var bs []Bucket
	seen := map[string]bool{}
	for _, g := range d.Command.Data.Groups {
		for _, x := range g.Buckets {
			if x.Disabled || x.ID == "" {
				continue
			}
			k := g.ID
			if k == "" {
				k = g.Name
			}
			id := k + "/" + x.ID
			if seen[id] {
				continue
			}
			seen[id] = true
			var v *float64
			if x.Fraction != nil {
				v = pct(*x.Fraction * 100)
			}
			if x.Amount != nil && *x.Amount < 0 {
				x.Amount = nil
			}
			if v == nil && x.Amount == nil {
				continue
			}
			label := x.Name
			if label == "" {
				label = x.ID
			}
			var reset int64
			if t, e := time.Parse(time.RFC3339, x.Reset); e == nil {
				reset = t.Unix()
			}
			w := map[string]int64{"5h": 300, "five_hour": 300, "weekly": 10080, "7d": 10080, "seven_day": 10080}[strings.ToLower(x.NativeWindow)]
			bs = append(bs, Bucket{ID: id, Label: g.Name + " / " + label, Remaining: v, Amount: x.Amount, Reset: reset, NativeWindow: w})
		}
	}
	return sample("agy", "usage --json", bs)
}
func codex(ctx context.Context) (Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := providerCommand(ctx, "codex", "app-server")
	cmd.Stderr = io.Discard
	in, e := cmd.StdinPipe()
	if e != nil {
		return Sample{}, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		return Sample{}, e
	}
	if e = cmd.Start(); e != nil {
		return Sample{}, e
	}
	defer func() { in.Close(); cancel(); cmd.Wait() }()
	enc := json.NewEncoder(in)
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 4096), 4*1024*1024)
	wait := func(id int) (json.RawMessage, error) {
		for sc.Scan() {
			var r struct {
				ID     *int            `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue
			}
			if r.ID != nil && *r.ID == id {
				if len(r.Error) > 0 && string(r.Error) != "null" {
					return nil, errors.New("Codex RPC error")
				}
				return r.Result, nil
			}
		}
		return nil, errors.New("Codex response missing or timeout")
	}
	if e = enc.Encode(map[string]any{"method": "initialize", "id": 1, "params": map[string]any{"clientInfo": map[string]string{"name": "quota_", "title": "quota_", "version": "0.1.0"}}}); e != nil {
		return Sample{}, e
	}
	if _, e = wait(1); e != nil {
		return Sample{}, e
	}
	if e = enc.Encode(map[string]any{"method": "initialized", "params": map[string]any{}}); e != nil {
		return Sample{}, e
	}
	if e = enc.Encode(map[string]any{"method": "account/rateLimits/read", "id": 2}); e != nil {
		return Sample{}, e
	}
	b, e := wait(2)
	if e != nil {
		return Sample{}, e
	}
	return parseCodex(b)
}
func agy(ctx context.Context) (Sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, e := providerCommand(ctx, "agy", "usage", "--json").Output()
	if e != nil {
		return Sample{}, errors.New("agy usage failed: check login and CLI >=1.5.22")
	}
	return parseAgy(b)
}
func nativeDir() string {
	if d := os.Getenv("QUOTA_HOME"); d != "" {
		return d
	}
	h, e := os.UserHomeDir()
	if e != nil {
		panic(e)
	}
	return filepath.Join(h, ".local", "state", "quota_")
}
func history(p string) []Sample {
	b, e := os.ReadFile(filepath.Join(nativeDir(), p+".json"))
	if e != nil {
		return nil
	}
	var h []Sample
	if json.Unmarshal(b, &h) != nil {
		return nil
	}
	return h
}
func store(s Sample) error {
	d := nativeDir()
	if e := os.MkdirAll(d, 0700); e != nil {
		return e
	}
	l, e := os.OpenFile(filepath.Join(d, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer l.Close()
	unlock, e := lockFile(l)
	if e != nil {
		return e
	}
	defer unlock()
	h := append(history(s.Provider), s)
	sort.SliceStable(h, func(i, j int) bool { return h[i].At < h[j].At })
	if len(h) > 1440 {
		h = h[len(h)-1440:]
	}
	b, e := json.Marshal(h)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(d, ".quota-")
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
	return os.Rename(f.Name(), filepath.Join(d, s.Provider+".json"))
}

func nativeFetch(ctx context.Context, id string) (Provider, error) {
	var s Sample
	var e error
	var cached bool
	switch id {
	case "claude":
		s, e = claudeUsage(ctx)
		if e == nil {
			// A persistence failure must not discard a successful live observation.
			_ = store(s)
		} else {
			h := history("claude")
			if len(h) == 0 {
				return Provider{}, e
			}
			s = h[len(h)-1]
			cached = true
			e = nil
		}
	case "codex":
		s, e = codex(ctx)
	case "antigravity":
		s, e = agy(ctx)
	default:
		return Provider{}, errors.New("unsupported provider")
	}
	if e != nil {
		return Provider{}, e
	}
	p := Provider{State: "OK", Measured: time.Unix(s.At, 0)}
	if cached {
		p.State = "CACHED"
		p.Error = "Claude /usage unavailable; showing last observation"
		if observationStale("claude", p.Measured, 0, time.Now()) {
			p.State = "STALE"
		}
	}
	for _, b := range s.Buckets {
		if b.Remaining == nil {
			continue
		}
		// Native source-specific IDs prevent mixing historical series of unknown scope.
		k := "extra:native:" + b.ID
		if id == "claude" {
			if b.ID == "five_hour" {
				k = "primary"
			} else if b.ID == "seven_day" {
				k = "secondary"
			}
		}
		if id == "codex" {
			if b.ID == "codex/primary" {
				k = "primary"
			} else if b.ID == "codex/secondary" {
				k = "secondary"
			}
		}
		// AGY may expose multiple model-specific buckets; never guess an account-wide one.
		label := safe(b.Label)
		v := 100 - *b.Remaining
		var reset time.Time
		if b.Reset > 0 {
			reset = time.Unix(b.Reset, 0)
		}
		if !reset.IsZero() && !reset.After(time.Now()) {
			p.State = "STALE"
		}
		p.Windows = append(p.Windows, Window{ID: k, Label: label, Used: &v, Minutes: int(b.NativeWindow), Reset: reset})
	}
	if len(p.Windows) == 0 {
		return Provider{}, errors.New("no percentage quota exposed")
	}
	if id == "claude" {
		// Each subscription window may independently be absent from statusLine.
		// Keep stable slots and represent unavailable values as nil, not zero.
		windows := []Window{
			{ID: "primary", Label: "five_hour", Minutes: 300},
			{ID: "secondary", Label: "seven_day", Minutes: 10080},
		}
		for _, w := range p.Windows {
			switch w.ID {
			case "primary":
				windows[0] = w
			case "secondary":
				windows[1] = w
			default:
				windows = append(windows, w)
			}
		}
		p.Windows = windows
	}
	return p, nil
}
func claudeHook() {
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 4*1024*1024))
	if e == nil {
		var s Sample
		s, e = parseClaude(b)
		if e == nil {
			e = store(s)
		}
		if e == nil {
			fmt.Print("quota_")
			for _, v := range s.Buckets {
				fmt.Printf(" | %s %.0f%% left", v.Label, *v.Remaining)
			}
			fmt.Println()
			return
		}
	}
	fmt.Println("quota_ | unavailable")
}
