package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

type remoteClient struct {
	base *url.URL
	token string
	client *http.Client
}

func newRemoteClient(raw, token string) (*remoteClient,error) {
	u,err:=url.Parse(raw)
	if err!=nil || u.Hostname()=="" || (u.Scheme!="http" && u.Scheme!="https") || u.User!=nil || u.RawQuery!="" || u.Fragment!="" || u.Opaque!="" {
		return nil,errors.New("--api requires an HTTP(S) server URL without credentials, query or fragment")
	}
	ip:=net.ParseIP(u.Hostname())
	loopback:=u.Hostname()=="localhost" || (ip!=nil && ip.IsLoopback())
	if u.Scheme=="http" && !loopback {
		if token!="" {
			return nil,errors.New("HTTPS required when sending QUOTA_WEB_TOKEN to a remote server")
		}
		if ip==nil || !ip.IsPrivate() {
			return nil,errors.New("unencrypted API requires a private IP or localhost; use HTTPS otherwise")
		}
	}
	return &remoteClient{u,token,&http.Client{
		Timeout:15*time.Second,
		CheckRedirect:func(_ *http.Request,_ []*http.Request) error {return http.ErrUseLastResponse},
	}},nil
}

func (c *remoteClient) get(ctx context.Context, path, query string, dst any) error {
	u:=*c.base
	u.Path=strings.TrimRight(u.Path,"/")+path
	u.RawPath=""
	u.RawQuery=query
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,u.String(),nil)
	if err!=nil{return err}
	req.Header.Set("Accept","application/json")
	if c.token!="" {req.Header.Set("Authorization","Bearer "+c.token)}
	resp,err:=c.client.Do(req)
	if err!=nil{return err}
	defer resp.Body.Close()
	if resp.StatusCode!=http.StatusOK {return fmt.Errorf("API %s: HTTP %d",path,resp.StatusCode)}
	const limit=32<<20
	b,err:=io.ReadAll(io.LimitReader(resp.Body,limit+1))
	if err!=nil{return err}
	if len(b)>limit{return errors.New("API response exceeds 32 MiB")}
	if err=json.Unmarshal(b,dst);err!=nil{return fmt.Errorf("API %s: invalid JSON",path)}
	return nil
}

type remoteQuota struct {
	Demo bool `json:"demo"`
	Collecting bool `json:"collecting"`
	Next time.Time `json:"next_refresh"`
	Providers []struct {
		ID string `json:"id"`
		State string `json:"state"`
		Error string `json:"error"`
		Observed time.Time `json:"observed_at"`
		Windows []struct {
			ID string `json:"id"`
			Label string `json:"label"`
			Minutes int `json:"window_minutes"`
			Remaining *float64 `json:"remaining_percent"`
			Reset time.Time `json:"reset_at"`
		} `json:"windows"`
	} `json:"providers"`
}

func (c *remoteClient) snapshot(ctx context.Context) (Snapshot,error) {
	var q remoteQuota
	if err:=c.get(ctx,"/v1/quota","",&q);err!=nil{return Snapshot{},err}
	var h struct {
		Demo bool `json:"demo"`
		Series History `json:"series"`
	}
	if err:=c.get(ctx,"/v1/history","range=3&end=0",&h);err!=nil{return Snapshot{},err}
	if q.Demo!=h.Demo || h.Series==nil {return Snapshot{},errors.New("invalid or inconsistent API snapshot")}
	s:=Snapshot{Remote:true,RemoteDemo:q.Demo,H:History{},Next:q.Next}
	seen:=map[string]bool{}
	for i,id:=range ids {
		s.P[i]=Provider{State:"WAIT"}
		for _,p:=range q.Providers {
			if p.ID!=id{continue}
			if seen[id]{return Snapshot{},errors.New("duplicate API provider")}
			seen[id]=true
			v:=Provider{State:safe(p.State),Error:safe(p.Error),Measured:p.Observed}
			for _,w:=range p.Windows {
				var used *float64
				if w.Remaining!=nil {used=pct(100-*w.Remaining)}
				v.Windows=append(v.Windows,Window{ID:w.ID,Label:safe(w.Label),Used:used,Minutes:w.Minutes,Reset:w.Reset})
			}
			s.P[i]=v
		}
	}
	if len(seen)==0{return Snapshot{},errors.New("no recognized API providers")}
	now:=time.Now()
	for k,points:=range h.Series {
		sort.SliceStable(points,func(i,j int)bool{return points[i].At.Before(points[j].At)})
		for _,p:=range points {
			if !p.At.Before(now.Add(-7*24*time.Hour)) && !p.At.After(now.Add(time.Minute)) {
				appendPoint(s.H,k,p)
			}
		}
	}
	prune(s.H,now)
	return s,nil
}

func (m *Monitor) remoteLoop(ctx context.Context) {
	for {
		start:=time.Now()
		m.mu.Lock()
		m.s.Busy=true
		m.mu.Unlock()
		s,err:=m.remote.snapshot(ctx)
		if ctx.Err()!=nil{return}
		m.mu.Lock()
		if err==nil {
			m.s=s
		} else {
			// Keep the last complete remote snapshot; never mix with local history.
			for i:=range m.s.P {
				p:=&m.s.P[i]
				p.State="ERROR"
				if len(p.Windows)>0 {p.State="STALE"}
				p.Error=safe(err.Error())
			}
		}
		wait:=max(1*time.Second,m.interval-time.Since(start))
		m.s.Next=time.Now().Add(wait)
		m.s.Busy=false
		m.mu.Unlock()
		timer:=time.NewTimer(wait)
		select {
		case <-ctx.Done(): timer.Stop();return
		case <-m.refresh: timer.Stop()
		case <-timer.C:
		}
	}
}
