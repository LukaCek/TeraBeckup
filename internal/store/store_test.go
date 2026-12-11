package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func openTest(t *testing.T,dir string) *Store {
	t.Helper()
	s,err:=Open(dir)
	if err!=nil { t.Fatal(err) }
	t.Cleanup(func(){s.Close()})
	return s
}
func enqueue(t *testing.T,s *Store) Job {
	t.Helper()
	j,err:=s.Enqueue(context.Background(),Spec{Repository:"test",Kind:Backup,Source:"/data/photos"})
	if err!=nil {t.Fatal(err)}
	return j
}
func TestLifecycleAndDurability(t *testing.T) {
	ctx:=context.Background()
	dir:=filepath.Join(t.TempDir(),"state")
	s:=openTest(t,dir)
	a:=enqueue(t,s)
	b,err:=s.Enqueue(ctx,Spec{Repository:"other",Kind:Check});if err!=nil{t.Fatal(err)}
	c:=enqueue(t,s)
	if err:=s.CancelQueued(ctx,c.ID); err!=nil {t.Fatal(err)}
	j,ok,err:=s.Claim(ctx);if err!=nil||!ok||j.ID!=a.ID||j.StartedAt==nil {t.Fatalf("claim: %+v %v %v",j,ok,err)}
	if _,ok,err:=s.Claim(ctx); err!=nil||ok {t.Fatalf("second claim: %v %v",ok,err)}
	if err:=s.CancelQueued(ctx,a.ID);!errors.Is(err,ErrTransition){t.Fatal(err)}
	if err:=s.Close();err!=nil {t.Fatal(err)}
	s=openTest(t,dir)
	j,err=s.Get(ctx,a.ID);if err!=nil||j.State!=Running{t.Fatalf("reopened: %+v %v",j,err)}
	if err:=s.Finish(ctx,a.ID,Interrupted,"process_lost");err!=nil{t.Fatal(err)}
	if err:=s.Finish(ctx,a.ID,Succeeded,"");!errors.Is(err,ErrTransition){t.Fatal(err)}
	j,ok,err=s.Claim(ctx);if err!=nil||!ok||j.ID!=b.ID{t.Fatalf("second: %+v %v %v",j,ok,err)}
	if err:=s.Finish(ctx,b.ID,Succeeded,"ok");err!=nil{t.Fatal(err)}
	jobs,err:=s.List(ctx,100);if err!=nil||len(jobs)!=3||jobs[0].State!=Canceled||jobs[1].State!=Succeeded||jobs[2].State!=Interrupted{t.Fatalf("list: %+v %v",jobs,err)}
}
func TestConcurrentClaimsAcrossConnections(t *testing.T) {
	ctx:=context.Background()
	dir:=filepath.Join(t.TempDir(),"state")
	a,b:=openTest(t,dir),openTest(t,dir)
	enqueue(t,a);enqueue(t,a)
	type result struct{ok bool;err error}
	ch:=make(chan result,2)
	var wg sync.WaitGroup
	for _,s:=range []*Store{a,b}{
		wg.Add(1);go func(s *Store){defer wg.Done();_,ok,err:=s.Claim(ctx);ch<-result{ok,err}}(s)
	}
	wg.Wait();close(ch)
	n:=0;for r:=range ch{if r.err!=nil{t.Fatal(r.err)};if r.ok{n++}}
	if n!=1{t.Fatalf("claimed %d jobs",n)}
}
func TestValidationAndPermissions(t *testing.T){
	ctx:=context.Background()
	dir:=filepath.Join(t.TempDir(),"state")
	s:=openTest(t,dir)
	for _,spec:=range []Spec{{Repository:"bad/path",Kind:Check},{Repository:"test",Kind:"exec"},{Repository:"test",Kind:Backup,Source:"/"},{Repository:"test",Kind:Restore,Target:"/tmp/restore",Snapshot:"latest"}}{
		if _,err:=s.Enqueue(ctx,spec);!errors.Is(err,ErrInvalid){t.Fatalf("accepted invalid spec %+v: %v",spec,err)}
	}
	if _,err:=s.List(ctx,0);!errors.Is(err,ErrInvalid){t.Fatal(err)}
	bad:=filepath.Join(t.TempDir(),"public");if err:=os.Mkdir(bad,0755);err!=nil{t.Fatal(err)}
	if x,err:=Open(bad);err==nil{x.Close();t.Fatal("accepted public state directory")}
}

func TestFreshSchemaSupportsCatalog(t *testing.T){
 s:=openTest(t,filepath.Join(t.TempDir(),"state"));ctx:=context.Background()
 var version int
 if err:=s.db.QueryRow("PRAGMA user_version").Scan(&version);err!=nil||version!=5{t.Fatal(version,err)}
 j,err:=s.Enqueue(ctx,Spec{Repository:"test",Kind:Catalog});if err!=nil{t.Fatal(err)}
 j,ok,err:=s.Claim(ctx);if err!=nil||!ok{t.Fatal(j,ok,err)}
 if err:=s.FinishWithCatalog(ctx,j.ID,[]SnapshotEntry{});err!=nil{t.Fatal(err)}
 c,err:=s.SnapshotCatalog(ctx,"test");if err!=nil||c.JobID!=j.ID||c.Entries==nil{t.Fatal(c,err)}
}
