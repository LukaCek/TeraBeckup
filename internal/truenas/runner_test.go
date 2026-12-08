package truenas

import(
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type fakeNAS struct{
	snap Snapshot
	exists bool
	creates int
	deletes int
	unhealthy atomic.Bool
	createUncertain bool
}
func(f *fakeNAS)Datasets(context.Context)([]Dataset,error){return []Dataset{goodDataset()},nil}
func(f *fakeNAS)Health(context.Context,string)(Health,error){return Health{Pool:"tank",GUID:"123",Allowed:!f.unhealthy.Load()},nil}
func(f *fakeNAS)createSnapshot(ctx context.Context,d,n string)(Snapshot,error){
	f.creates++;f.exists=true;f.snap=Snapshot{ID:d+"@"+n,Dataset:d,Name:n,TXG:"123"}
	if f.createUncertain{return Snapshot{},errors.New("lost response")}
	return f.snap,nil
}
func(f *fakeNAS)findSnapshot(context.Context,string,string)(Snapshot,bool,error){return f.snap,f.exists,nil}
func(f *fakeNAS)deleteCreated(ctx context.Context,s Snapshot)error{
	if !f.exists||s!=f.snap{return errors.New("wrong snapshot")}
	f.deletes++;f.exists=false;return nil
}
type fakeBackup struct{
	snapCalls int
	liveCalls int
	run func(context.Context,io.Writer)error
}
func(f *fakeBackup)Run(context.Context,store.Job,io.Writer)error{f.liveCalls++;return nil}
func(f *fakeBackup)RunSnapshot(ctx context.Context,j store.Job,path string,w io.Writer)error{
	f.snapCalls++
	if !strings.HasPrefix(path,"/mnt/tank/photos/.zfs/snapshot/terabeckup-"){return errors.New("not a snapshot path")}
	if f.run!=nil{return f.run(ctx,w)}
	fmt.Fprintf(w,"{\"message_type\":\"summary\",\"snapshot_id\":\"%s\"}\n",strings.Repeat("a",64))
	return nil
}
func runnerFixture(t *testing.T)(*Runner,*fakeNAS,*fakeBackup,store.Job){
	t.Helper()
	dir:=filepath.Join(t.TempDir(),"state");if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}
	journal,err:=OpenJournal(dir);if err!=nil{t.Fatal(err)}
	nas:=&fakeNAS{};b:=&fakeBackup{}
	r:=&Runner{api:nas,base:b,journal:journal,selection:Selection{"tank/photos","/mnt/tank/photos","123"},repository:"test",verify:func(string,string)error{return nil},poll:10*time.Millisecond}
	j:=store.Job{ID:1,State:store.Running,Spec:store.Spec{Repository:"test",Kind:store.Backup,Source:"/mnt/tank/photos"}}
	return r,nas,b,j
}
func TestSnapshotRunnerSuccess(t *testing.T){
	r,n,b,j:=runnerFixture(t)
	if err:=r.Run(context.Background(),j,io.Discard);err!=nil{t.Fatal(err)}
	if n.creates!=1||n.deletes!=1||b.snapCalls!=1||b.liveCalls!=0{t.Fatal("unexpected lifecycle")}
	if _,ok,err:=r.journal.Pending("test");ok||err!=nil{t.Fatal(ok,err)}
}
func TestSnapshotRunnerFailClosed(t *testing.T){
	for _,scenario:=range []string{"degraded","mount","create","backup","summary","monitor"}{
		t.Run(scenario,func(t *testing.T){
			r,n,b,j:=runnerFixture(t)
			switch scenario{
			case "degraded":n.unhealthy.Store(true)
			case "mount":r.verify=func(p,id string)error{if strings.Contains(p,"/.zfs/"){return ErrMount};return nil}
			case "create":n.createUncertain=true
			case "backup":b.run=func(context.Context,io.Writer)error{return errors.New("failed")}
			case "summary":b.run=func(context.Context,io.Writer)error{return nil}
			case "monitor":b.run=func(ctx context.Context,w io.Writer)error{n.unhealthy.Store(true);<-ctx.Done();return ctx.Err()}
			}
			ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
			if err:=r.Run(ctx,j,io.Discard);err==nil{t.Fatal("unsafe operation succeeded")}
			if n.deletes!=0||b.liveCalls!=0{t.Fatal("unsafe cleanup or live fallback")}
			_,pending,err:=r.journal.Pending("test")
			if err!=nil||pending!=(scenario!="degraded"){t.Fatal(pending,err)}
			if scenario=="degraded"&&n.creates!=0{t.Fatal("snapshot created on degraded pool")}
			if pending{
				n.unhealthy.Store(false)
				if err:=r.ReconcileAbsent(ctx,true);!errors.Is(err,ErrPending){t.Fatal(err)}
				j.Spec.Kind=store.Check;j.Spec.Source=""
				if err:=r.Run(ctx,j,io.Discard);err==nil{t.Fatal("recovery bypassed journal")}
				n.exists=false
				if err:=r.ReconcileAbsent(ctx,false);err==nil{t.Fatal("unconfirmed reconciliation")}
				if err:=r.ReconcileAbsent(ctx,true);err!=nil{t.Fatal(err)}
			}
		})
	}
}
func TestMountIdentity(t *testing.T){
	line:="42 1 0:44 / /mnt/tank/photos ro,nosuid - zfs tank/photos rw,xattr\n"
	if err:=verifyMountinfo(strings.NewReader(line),"/mnt/tank/photos","tank/photos");err!=nil{t.Fatal(err)}
	for _,bad:=range []string{strings.Replace(line,"ro,nosuid","rw,nosuid",1),strings.Replace(line,"- zfs","- ext4",1),strings.Replace(line,"tank/photos rw","tank/other rw",1),line+line,strings.Replace(line,"0:44 / ","0:44 /sub ",1)}{
		if err:=verifyMountinfo(strings.NewReader(bad),"/mnt/tank/photos","tank/photos");err==nil{t.Fatal("unsafe mount passed",bad)}
	}
}

func TestDynamicSnapshotSuperblockReadOnly(t *testing.T){
	name:="terabeckup-1-aaaaaaaaaaaaaaaaaaaaaaaa"
	path:="/mnt/tank/photos/.zfs/snapshot/"+name
	source:="tank/photos@"+name
	line:="317 422 0:54 / "+path+" rw,relatime master:321 - zfs "+source+" ro,xattr,noacl\n"
	if err:=verifyMountinfo(strings.NewReader(line),path,source);err!=nil{t.Fatal(err)}
	static:=strings.Replace(line," rw,relatime"," ro,relatime",1)
	if err:=verifyMountinfo(strings.NewReader(static),path,source);err!=nil{t.Fatal(err)}
	for _,bad:=range []string{
		strings.Replace(line," ro,xattr"," rw,xattr",1),
		strings.Replace(static," ro,xattr"," rw,xattr",1),
		strings.Replace(line,"- zfs ","- ext4 ",1),
		strings.Replace(line,source,"tank/other@"+name,1),
		line+line,
		strings.Replace(line,"0:54 / ","0:54 /sub ",1),
	}{if err:=verifyMountinfo(strings.NewReader(bad),path,source);err==nil{t.Fatal("unsafe snapshot accepted",bad)}}
	live:="42 1 0:44 / /mnt/tank/photos rw,nosuid - zfs tank/photos ro,xattr\n"
	if err:=verifyMountinfo(strings.NewReader(live),"/mnt/tank/photos","tank/photos");err==nil{t.Fatal("live bind not explicitly read-only")}
}
