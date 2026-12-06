package engine

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

func TestActiveCancelBlocksQueue(t *testing.T){
	s:=open(t);a,b:=queue(t,s,"test"),queue(t,s,"test")
	started:=make(chan struct{})
	r:=runnerFunc(func(ctx context.Context,j store.Job,w io.Writer)error{close(started);<-ctx.Done();return ctx.Err()})
	e:=New(s,map[string]Runner{"test":r})
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	done:=make(chan error,1);go func(){done<-e.Serve(ctx,5*time.Millisecond)}()
	select{case <-started:case <-time.After(5*time.Second):t.Fatal("not started")}
	if err:=s.RequestCancel(ctx,a.ID);err!=nil{t.Fatal(err)}
	deadline:=time.Now().Add(5*time.Second)
	for time.Now().Before(deadline){
		j,err:=s.Get(ctx,a.ID);if err!=nil{t.Fatal(err)}
		if j.State==store.Canceled{
			second,err:=s.Get(ctx,b.ID);if err!=nil||second.State!=store.Queued{t.Fatal(second,err)}
			blocks,err:=s.Blocks(ctx);if err!=nil||len(blocks)!=1{t.Fatal(blocks,err)}
			cancel();if err:=<-done;err!=nil{t.Fatal(err)};return
		}
		time.Sleep(10*time.Millisecond)
	}
	t.Fatal("cancellation not recorded")
}

func TestOfflineRecoveryRequiresConfirmationAndOwner(t *testing.T){
	s:=open(t);ctx:=context.Background();a:=queue(t,s,"test")
	if _,ok,err:=s.Claim(ctx);err!=nil||!ok{t.Fatal(ok,err)}
	if err:=RecoverOffline(ctx,s,a.ID,false);err==nil{t.Fatal("unconfirmed recovery accepted")}
	owner,err:=s.AcquireOwner();if err!=nil{t.Fatal(err)}
	if err:=RecoverOffline(ctx,s,a.ID,true);!errors.Is(err,store.ErrOwnerBusy){t.Fatal(err)}
	if err:=owner.Close();err!=nil{t.Fatal(err)}
	if err:=RecoverOffline(ctx,s,a.ID,true);err!=nil{t.Fatal(err)}
	j,err:=s.Get(ctx,a.ID);if err!=nil||j.State!=store.Interrupted{t.Fatal(j,err)}
	blocks,err:=s.Blocks(ctx);if err!=nil||len(blocks)!=1{t.Fatal(blocks,err)}
}
