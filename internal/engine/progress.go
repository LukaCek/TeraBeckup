package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

// Only parse Restic status messages. Do not retain raw stderr/HTTP notices or
// filenames. Bound the partial line buffer to protect memory use.
type progressWriter struct{
	state *store.Store
	id int64
	pending []byte
	drop bool
	snapshot string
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
		Fraction float64 `json:"percent_done"`
		BytesDone int64 `json:"bytes_done"`
		TotalBytes int64 `json:"total_bytes"`
	}
	if json.Unmarshal(line,&status)!=nil{return}
	if status.Type=="summary"&&store.ValidSnapshot(status.Snapshot){p.snapshot=status.Snapshot;return}
	if status.Type!="status"{return}
	ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second)
	defer cancel()
	// Progress is best-effort; execution outcome remains authoritative.
	_ = p.state.UpdateProgress(ctx,p.id,store.Progress{Fraction:status.Fraction,BytesDone:status.BytesDone,TotalBytes:status.TotalBytes})
}
