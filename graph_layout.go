package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// The legend mirrors quota-go-v2's single row on desktop. Narrow displays
// wrap between entries, never inside an ANSI sequence or provider name.
func originalGraphLegend(width, periods int, legacy bool) []string {
	tags:=[]string{"C Claude","X Codex","A Antigravity","M Mean(3)"}
	if !legacy && periods==2 {tags=[]string{"· Claude","· Codex","· Antigravity","· Mean(3)"}}
	cs:=[]string{colors[0],colors[1],colors[2],"\x1b[38;5;220m"}
	var parts []string
	for i,tag:=range tags {parts=append(parts,cs[i]+tag+reset)}
	if !legacy && periods==3 {parts=append(parts,graphDim+"· 7d"+reset)}
	var out []string
	line:=""
	for _,part:=range parts {
		if line!="" && cellLen(line+"  "+part)>width {
			out=append(out,line)
			line=""
		}
		if line=="" {line=" "+part} else {line+="  "+part}
	}
	if line!="" {out=append(out,line)}
	return out
}

// v2 axis geometry; the current overlay keeps real timestamps, period
// toggles, marker-free weekly dots and the newer overlap rotation.
func originalGraphBody(curves []series,end time.Time,span time.Duration,rangeName string,width,height int,left,periods,live bool) []string {
	rows:=overlayStyled(curves,end,span,width,height,left,periods)
	out:=make([]string,0,height+2)
	for i,row:=range rows {
		label:=fmt.Sprintf("%3d",int(math.Round(100-float64(i)*100/float64(height-1))))
		out=append(out,graphDim+label+" │"+reset+row)
	}
	out=append(out,graphDim+"    └"+strings.Repeat("─",width)+reset)
	startLabel,endLabel:="-"+rangeName,"now"
	if !live {
		startLabel=end.Add(-span).Local().Format("01-02 15:04")
		endLabel=end.Local().Format("01-02 15:04")
		// The narrowest Dashboard chart has 24 cells; the dates fit,
		// but shorter direct calls still retain a readable relative label.
		if len(startLabel)+len(endLabel)>width {startLabel="-"+rangeName}
	}
	out=append(out,graphDim+"     "+pad(startLabel,width-len(endLabel))+endLabel+reset)
	return out
}
