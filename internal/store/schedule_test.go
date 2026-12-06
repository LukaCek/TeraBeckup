package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestScheduleCoalescingAndPersistence(t *testing.T){
	ctx:=context.Background()
	dir:=filepath.Join(t.TempDir(),"state")
	s:=openTest(t,dir)
	now:=time.Date(2026,12,6,3,0,0,0,time.UTC)
	v:=Schedule{ID:"daily",Repository:"test",Source:"/data/photos",IntervalMS:60000,NextDueMS:now.UnixMilli(),Enabled:true}
	if err:=s.PutSchedule(ctx,v);err!=nil{t.Fatal(err)}
	due:=func(at time.Time,want int){t.Helper();n,err:=s.EnqueueDue(ctx,at);if err!=nil||n!=want{t.Fatalf("due: %d %v want %d",n,err,want)}}
	due(now,1);due(now,0);due(now.Add(5*time.Minute),0)
	j,ok,err:=s.Claim(ctx);if err!=nil||!ok||j.ScheduleID!="daily"{t.Fatalf("claim: %+v %v %v",j,ok,err)}
	if err:=s.UpdateProgress(ctx,j.ID,Progress{Fraction:0.5,BytesDone:5,TotalBytes:10});err!=nil{t.Fatal(err)}
	j,err=s.Get(ctx,j.ID);if err!=nil||j.Progress.Fraction!=0.5{t.Fatalf("progress: %+v %v",j,err)}
	if err:=s.Finish(ctx,j.ID,Succeeded,"ok");err!=nil{t.Fatal(err)}
	if err:=s.UpdateProgress(ctx,j.ID,Progress{});!errors.Is(err,ErrTransition){t.Fatal(err)}
	if err:=s.Close();err!=nil{t.Fatal(err)}
	s=openTest(t,dir)
	due(now.Add(5*time.Minute),0);due(now.Add(10*time.Minute),1)
	rows,err:=s.Schedules(ctx);if err!=nil||len(rows)!=1||rows[0].NextDueMS!=now.Add(11*time.Minute).UnixMilli(){t.Fatalf("schedule: %+v %v",rows,err)}
	jobs,err:=s.List(ctx,100);if err!=nil||len(jobs)!=2{t.Fatalf("jobs: %+v %v",jobs,err)}
}
func TestOwnerExclusive(t *testing.T){
	dir:=filepath.Join(t.TempDir(),"state")
	a,b:=openTest(t,dir),openTest(t,dir)
	owner,err:=a.AcquireOwner();if err!=nil{t.Fatal(err)}
	if other,err:=b.AcquireOwner();!errors.Is(err,ErrOwnerBusy){if other!=nil{other.Close()};t.Fatalf("second owner: %v",err)}
	if err:=owner.Close();err!=nil{t.Fatal(err)}
	owner,err=b.AcquireOwner();if err!=nil{t.Fatal(err)}
	owner.Close()
}
