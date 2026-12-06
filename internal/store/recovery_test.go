package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestBlockedRepositoryRecovery(t *testing.T){
	ctx:=context.Background();s:=openTest(t,filepath.Join(t.TempDir(),"state"))
	first,second:=enqueue(t,s),enqueue(t,s)
	other,err:=s.Enqueue(ctx,Spec{Repository:"other",Kind:Check});if err!=nil{t.Fatal(err)}
	j,ok,err:=s.Claim(ctx);if err!=nil||!ok||j.ID!=first.ID{t.Fatal(j,ok,err)}
	if err:=s.RequestCancel(ctx,j.ID);err!=nil{t.Fatal(err)}
	j,err=s.Get(ctx,j.ID);if err!=nil||!j.CancelRequested||j.State!=Running{t.Fatal(j,err)}
	if err:=s.Finish(ctx,j.ID,Canceled,"cancel_requested");err!=nil{t.Fatal(err)}
	blocks,err:=s.Blocks(ctx);if err!=nil||len(blocks)!=1||blocks[0].JobID!=first.ID{t.Fatal(blocks,err)}
	j,ok,err=s.Claim(ctx);if err!=nil||!ok||j.ID!=other.ID{t.Fatal(j,ok,err)}
	if err:=s.Finish(ctx,j.ID,Succeeded,"ok");err!=nil{t.Fatal(err)}
	if _,ok,err:=s.Claim(ctx);ok||err!=nil{t.Fatal(ok,err)}
	if _,err:=s.EnqueueRecovery(ctx,"test",false);!errors.Is(err,ErrInvalid){t.Fatal(err)}
	recovery,err:=s.EnqueueRecovery(ctx,"test",true);if err!=nil{t.Fatal(err)}
	if _,err:=s.EnqueueRecovery(ctx,"test",true);!errors.Is(err,ErrTransition){t.Fatal(err)}
	j,ok,err=s.Claim(ctx);if err!=nil||!ok||j.ID!=recovery.ID||!j.RecoveryCheck{t.Fatal(j,ok,err)}
	if err:=s.Finish(ctx,j.ID,Failed,"restic_failed");err!=nil{t.Fatal(err)}
	if _,ok,err:=s.Claim(ctx);ok||err!=nil{t.Fatal(ok,err)}
	recovery,err=s.EnqueueRecovery(ctx,"test",true);if err!=nil{t.Fatal(err)}
	j,ok,err=s.Claim(ctx);if err!=nil||!ok||j.ID!=recovery.ID{t.Fatal(j,ok,err)}
	if err:=s.Finish(ctx,j.ID,Succeeded,"ok");err!=nil{t.Fatal(err)}
	blocks,err=s.Blocks(ctx);if err!=nil||len(blocks)!=0{t.Fatal(blocks,err)}
	j,ok,err=s.Claim(ctx);if err!=nil||!ok||j.ID!=second.ID{t.Fatal(j,ok,err)}
}
