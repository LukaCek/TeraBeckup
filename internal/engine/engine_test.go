package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)
type runnerFunc func(context.Context,store.Job,io.Writer)error
func(f runnerFunc)Run(ctx context.Context,j store.Job,w io.Writer)error{return f(ctx,j,w)}
func open(t *testing.T)*store.Store{
	t.Helper();s,err:=store.Open(filepath.Join(t.TempDir(),"state"));if err!=nil{t.Fatal(err)};t.Cleanup(func(){s.Close()});return s
}
func queue(t *testing.T,s *store.Store,repo string)store.Job{
	t.Helper();j,err:=s.Enqueue(context.Background(),store.Spec{Repository:repo,Kind:store.Check});if err!=nil{t.Fatal(err)};return j
}
func TestWorkerAndProgress(t *testing.T){
	s:=open(t)
	a,b:=queue(t,s,"test"),queue(t,s,"missing")
	r:=runnerFunc(func(ctx context.Context,j store.Job,w io.Writer)error{
		fmt.Fprint(w,strings.Repeat("x",maxLine+1),"\n")
		fmt.Fprint(w,"{\"message_type\":\"sta")
		fmt.Fprintln(w,"tus\",\"percent_done\":0.5,\"bytes_done\":10,\"total_bytes\":20}")
		return nil
	})
	e:=New(s,map[string]Runner{"test":r})
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	done:=make(chan error,1);go func(){done<-e.Serve(ctx,5*time.Millisecond)}()
	deadline:=time.Now().Add(5*time.Second)
	for time.Now().Before(deadline){
		select{case err:=<-done:t.Fatalf("engine stopped: %v",err);default:}
		j,err:=s.Get(ctx,b.ID);if err!=nil{t.Fatal(err)}
		if j.State==store.Failed{
			first,err:=s.Get(ctx,a.ID);if err!=nil||first.State!=store.Succeeded||first.Progress.Fraction!=0.5||j.ResultCode!="unknown_repository"{t.Fatalf("results: %+v %+v %v",first,j,err)}
			cancel();if err:=<-done;err!=nil{t.Fatal(err)};return
		}
		time.Sleep(10*time.Millisecond)
	}
	t.Fatal("jobs did not finish")
}
func TestRefusesUnresolvedJob(t *testing.T){
	s:=open(t);queue(t,s,"test")
	if _,ok,err:=s.Claim(context.Background());err!=nil||!ok{t.Fatal(ok,err)}
	e:=New(s,nil)
	if err:=e.Serve(context.Background(),time.Second);!errors.Is(err,ErrUnresolvedJob){t.Fatal(err)}
}

func TestEmergencyErrorExamplesBoundedAndRelative(t *testing.T){
 p:=&progressWriter{emergencySource:"/mnt/tank/photos"}
 p.parse([]byte(`{"message_type":"error","item":"/mnt/tank/photos/private.txt"}`))
 p.parse([]byte(`{"message_type":"error","item":"/etc/outside"}`))
 p.parse([]byte(`{"message_type":"error","item":"nested/other.txt"}`))
 if p.readErrors!=3||len(p.readErrorExamples)!=2||p.readErrorExamples[0]!="private.txt"||p.readErrorExamples[1]!="nested/other.txt"{t.Fatal(p)}
}
