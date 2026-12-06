// Package engine executes the durable queue serially under an OS ownership lock.
package engine

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

var ErrUnresolvedJob=errors.New("previous running job requires operator recovery")

type Runner interface{
	Run(context.Context,store.Job,io.Writer)error
}

type Engine struct{
	state *store.Store
	runners map[string]Runner
}

func New(state *store.Store,runners map[string]Runner)*Engine{
	copyOf:=make(map[string]Runner,len(runners))
	for id,r:=range runners{copyOf[id]=r}
	return &Engine{state:state,runners:copyOf}
}

// Serve is intentionally single-worker. It will not take over a job left
// running by another process; this requires an explicit recovery workflow.
func(e *Engine)Serve(ctx context.Context,poll time.Duration)error{
	if poll<=0{return errors.New("poll interval must be positive")}
	owner,err:=e.state.AcquireOwner()
	if err!=nil{return err}
	defer owner.Close()
	if _,active,err:=e.state.Active(ctx);err!=nil{return err}else if active{return ErrUnresolvedJob}
	ticker:=time.NewTicker(poll)
	defer ticker.Stop()
	for{
		if ctx.Err()!=nil{return nil}
		if _,err:=e.state.EnqueueDue(ctx,time.Now());err!=nil{if ctx.Err()!=nil{return nil};return err}
		j,ok,err:=e.state.Claim(ctx)
		if err!=nil{if ctx.Err()!=nil{return nil};return err}
		if ok{
			if err:=e.execute(ctx,j);err!=nil{return err}
			continue
		}
		select{case <-ctx.Done():return nil;case <-ticker.C:}
	}
}

func(e *Engine)execute(ctx context.Context,j store.Job)error{
	state,code:=store.Failed,"unknown_repository"
	if r:=e.runners[j.Spec.Repository];r!=nil{
		p:=&progressWriter{state:e.state,id:j.ID}
		err:=r.Run(ctx,j,p)
		switch{
		case ctx.Err()!=nil:state,code=store.Interrupted,"service_stopped"
		case err!=nil:state,code=store.Failed,"restic_failed"
		default:
			state,code=store.Succeeded,"ok"
			if j.Spec.Kind==store.Prune{code="dry_run"}
		}
	}
	// The service context may have been canceled. The terminal write must
	// still have a bounded independent context.
	save,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	return e.state.Finish(save,j.ID,state,code)
}
