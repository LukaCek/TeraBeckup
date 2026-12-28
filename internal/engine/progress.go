package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

// Only parse Restic status messages. Do not retain raw stderr/HTTP notices or ordinary backup filenames. Emergency mode keeps only bounded
// relative path examples. Bound the partial line buffer to protect memory use.
type progressWriter struct{
	state *store.Store
	id int64
	pending []byte
	drop bool
	snapshot string
	readErrors int64
	emergencySource string
	readErrorExamples []string
}
const maxLine=64*1024

func(p *progressWriter)Write(b []byte)(int,error){
	n:=len(b)
	for len(b)>0{
		i:=bytes.IndexByte(b,'\n')
		if i<0{
			if !p.drop&&len(p.pending)+len(b)<=maxLine{p.pending=append(p.pending,b...)}else{p.pending=nil;p.drop=true}
			break
		}
		if !p.drop&&len(p.pending)+i<=maxLine{
			p.pending=append(p.pending,b[:i]...)
			p.parse(p.pending)
		}
		p.pending=p.pending[:0];p.drop=false;b=b[i+1:]
	}
	return n,nil
}

func(p *progressWriter)parse(line []byte){
	var status struct{
		Type string `json:"message_type"`
		Snapshot string `json:"snapshot_id"`
		ErrorCount int64 `json:"error_count"`
		Item string `json:"item"`
		Fraction float64 `json:"percent_done"`
		BytesDone int64 `json:"bytes_done"`
		TotalBytes int64 `json:"total_bytes"`
	}
	if json.Unmarshal(line,&status)!=nil{return}
	if status.Type=="error"&&p.readErrors<1000000000{p.readErrors++;p.example(status.Item)}
	if status.ErrorCount>p.readErrors&&status.ErrorCount<=1000000000{p.readErrors=status.ErrorCount}
	if status.Type=="summary"&&store.ValidSnapshot(status.Snapshot){p.snapshot=status.Snapshot;return}
	if status.Type!="status"{return}
	ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
	defer cancel()
	// Progress is best-effort; execution outcome remains authoritative.
	_ = p.state.UpdateProgress(ctx,p.id,store.Progress{Fraction:status.Fraction,BytesDone:status.BytesDone,TotalBytes:status.TotalBytes})
}

// Emergency-only bounded relative path examples omit backend errors and raw logs.
func(p *progressWriter)example(item string){
 if p.emergencySource==""||item==""||len(p.readErrorExamples)>=50{return}
 if !filepath.IsAbs(item){item=filepath.Join(p.emergencySource,item)}
 rel,err:=filepath.Rel(p.emergencySource,item)
 if err!=nil||len(rel)>512||!utf8.ValidString(rel)||rel==".."||strings.HasPrefix(rel,"../"){return}
 for _,r:=range rel{if unicode.IsControl(r){return}}
 for _,old:=range p.readErrorExamples{if old==rel{return}}
 p.readErrorExamples=append(p.readErrorExamples,rel)
}
