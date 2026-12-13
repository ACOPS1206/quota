package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRemoteSnapshot(t *testing.T) {
	now:=time.Now().Truncate(time.Second)
	m:=&Monitor{s:Snapshot{H:History{}}}
	seedDemo(&m.s)
	m.s.P[0].Windows[0].Used=nil
	m.s.P[0].Error="example"
	m.s.Next=now.Add(time.Minute)
	server:=httptest.NewServer(webHandler(m,true,"test-password-123456","",nil))
	defer server.Close()
	c,e:=newRemoteClient(server.URL,"test-password-123456")
	if e!=nil{t.Fatal(e)}
	s,e:=c.snapshot(context.Background())
	if e!=nil{t.Fatal(e)}
	if !s.Remote || !s.RemoteDemo || len(s.H)==0 || len(s.P[0].Windows)!=2 || s.P[0].Windows[0].Used!=nil || s.P[0].Error!="example" || !s.Next.Equal(m.s.Next) {t.Fatal("invalid snapshot",s.P[0])}
	c.token="wrong"
	if _,e=c.snapshot(context.Background());e==nil{t.Fatal("unauthorized accepted")}
}

func TestRemoteURLPolicy(t *testing.T) {
	for _,x:=range []struct{url,token string;ok bool}{
		{"http://192.168.219.101:8787","",true},
		{"http://192.168.219.101:8787","token",false},
		{"http://127.0.0.1:8787","token",true},
		{"https://example.com/quota","token",true},
		{"http://example.com","",false},
		{"https://user:secret@example.com","",false},
		{"https://example.com/?token=x","",false},
	} {
		_,e:=newRemoteClient(x.url,x.token)
		if (e==nil)!=x.ok{t.Fatal(x,e)}
	}
	s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){http.Redirect(w,r,"/other",302)}))
	defer s.Close()
	c,e:=newRemoteClient(s.URL,"")
	if e!=nil{t.Fatal(e)}
	if _,e=c.snapshot(context.Background());e==nil{t.Fatal("redirect accepted")}
}
