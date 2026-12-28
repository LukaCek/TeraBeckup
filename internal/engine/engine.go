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
	emergencyOnly bool
}

func New(state *store.Store,runners map[string]Runner)*Engine{
	copyOf:=make(map[string]Runner,len(runners))
	for id,r:=range runners{copyOf[id]=r}
	return &Engine{state:state,runners:copyOf}
}

// EmergencyOnly leaves ordinary backup jobs and schedules untouched.
func(e *Engine)EmergencyOnly()*Engine{e.emergencyOnly=true;return e}

// Serve is intentionally single-worker. It will not take over a job left
// running by another process; this requires an explicit recovery workflow.
func(e *Engine)Serve(ctx context.Context,poll time.Duration)error{
	return e.ServeReady(ctx,poll,nil)
}
func(e *Engine)ServeReady(ctx context.Context,poll time.Duration,ready chan<-struct{})error{
	if poll<=0{return errors.New("poll interval must be positive")}
	owner,err:=e.state.AcquireOwner()
	if err!=nil{return err}
	defer owner.Close()
	if _,active,err:=e.state.Active(ctx);err!=nil{return err}else if active{return ErrUnresolvedJob}
	if ready!=nil{close(ready)}
	ticker:=time.NewTicker(poll)
	defer ticker.Stop()
	for{
		if ctx.Err()!=nil{return nil}
		if !e.emergencyOnly {if _,err:=e.state.EnqueueDue(ctx,time.Now());err!=nil{if ctx.Err()!=nil{return nil};return err}}
        claim:=e.state.Claim
        if e.emergencyOnly{claim=e.state.ClaimEmergency}
        j,ok,err:=claim(ctx)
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
	snapshot:=""
	partial:=""
	var readErrors int64
	var readErrorExamples []string
	var catalog []store.SnapshotEntry
	if r:=e.runners[j.Spec.Repository];r!=nil{
		p:=&progressWriter{state:e.state,id:j.ID}
		if j.Spec.EmergencyPoolGUID!=""{p.emergencySource=j.Spec.Source}
		runCtx,stop:=context.WithCancel(ctx)
		watchDone:=make(chan struct{})
		go e.watchCancel(runCtx,j.ID,stop,watchDone)
		var output io.Writer=p
		var catalogOutput catalogWriter
		if j.Spec.Kind==store.Catalog{output=&catalogOutput}
		err:=r.Run(runCtx,j,output)
		requested:=runCtx.Err()!=nil
		stop();<-watchDone
		switch{
		case ctx.Err()!=nil:state,code=store.Interrupted,"service_stopped"
		case requested:state,code=store.Canceled,"cancel_requested"
		case err!=nil:
			state,code=store.Failed,"restic_failed"
			var classified interface{JobResultCode()string}
			if errors.As(err,&classified){code=classified.JobResultCode()}
			if code=="emergency_partial_snapshot"{if store.ValidSnapshot(p.snapshot){partial=p.snapshot}else{code="emergency_partial_unconfirmed"}}
		default:
			state,code=store.Succeeded,"ok"
			if j.Spec.Kind==store.Prune{code="dry_run"}
			if j.Spec.Kind==store.Restore{code=store.RestoreVerified}
			if j.Spec.Kind==store.Catalog{
				var err error
				catalog,err=catalogOutput.entries();if err!=nil{state,code=store.Failed,"catalog_invalid";catalog=nil}
			}
			if j.Spec.Kind==store.Backup{
				if store.ValidSnapshot(p.snapshot){snapshot=p.snapshot}else{state,code=store.Interrupted,"snapshot_id_unconfirmed"}
                if j.Spec.EmergencyPoolGUID!=""&&snapshot!=""{code="emergency_live_snapshot_listed"}
				if j.Spec.EmergencyPoolGUID!=""&&p.readErrors>0 {
                    if snapshot!=""{partial=snapshot;snapshot="";state,code=store.Failed,"emergency_partial_snapshot"}else{state,code=store.Interrupted,"emergency_partial_unconfirmed"}
                }
			}
		}
		readErrors=p.readErrors
		readErrorExamples=p.readErrorExamples
	}
	// The service context may have been canceled. The terminal write must
	// still have a bounded independent context.
	save,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	if catalog!=nil&&state==store.Succeeded{return e.state.FinishWithCatalog(save,j.ID,catalog)}
	if j.Spec.EmergencyPoolGUID!=""{return e.state.FinishEmergency(save,j.ID,state,code,snapshot,partial,readErrors,readErrorExamples...)}
	return e.state.FinishWithSnapshot(save,j.ID,state,code,snapshot)
}

func(e *Engine)watchCancel(ctx context.Context,id int64,stop context.CancelFunc,done chan<-struct{}){
	defer close(done)
	ticker:=time.NewTicker(100*time.Millisecond)
	defer ticker.Stop()
	for{
		if ctx.Err()!=nil{return}
		j,err:=e.state.Get(ctx,id)
		if err==nil&&j.CancelRequested{stop();return}
		select{case <-ctx.Done():return;case <-ticker.C:}
	}
}

// RecoverOffline requires an explicit operator check for external processes.
// It never removes remote locks or resumes a backup.
func RecoverOffline(ctx context.Context,s *store.Store,id int64,confirmed bool)error{
	if !confirmed{return errors.New("operator must verify all previous processes are stopped")}
	owner,err:=s.AcquireOwner();if err!=nil{return err};defer owner.Close()
	j,ok,err:=s.Active(ctx);if err!=nil{return err}
	if !ok||j.ID!=id{return store.ErrTransition}
	return s.Finish(ctx,id,store.Interrupted,"operator_confirmed_process_gone")
}
