package truenas

import(
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/engine"
	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/gorilla/websocket"
)

// Full synthetic path: TLS JSON-RPC mock -> snapshot runner -> real Restic ->
// persistent job result -> restore. Mount identity is deliberately mocked;
// this test is not a substitute for real ZFS testing.
func TestSyntheticTrueNASRoundTrip(t *testing.T){
	simRoot:=os.Getenv("TRUENAS_SIM_ROOT")
	if simRoot==""{t.Skip("requires dedicated ephemeral simulator root")}
	if simRoot!="/mnt/terabeckup-ci"{t.Fatal("unexpected simulator root")}
	restic,err:=exec.LookPath("restic");if err!=nil{t.Fatal(err)}
	source,err:=os.MkdirTemp(simRoot,"dataset-");if err!=nil{t.Fatal(err)}
	t.Cleanup(func(){os.RemoveAll(source)})
	dataset:="terabeckup-ci/"+filepath.Base(source)
	selection:=Selection{Dataset:dataset,Source:source,PoolGUID:"123"}
	if err:=selection.Validate();err!=nil{t.Fatal(err)}
	live:=filepath.Join(source,"note.txt")
	if err:=os.WriteFile(live,[]byte("before-v1"),0600);err!=nil{t.Fatal(err)}

	var mu sync.Mutex
	var snap Snapshot
	creates,deletes:=0,0
	connConfig:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		mu.Lock();defer mu.Unlock()
		switch req.Method{
		case "pool.dataset.query":
			_ = reply(conn,req.ID,[]Dataset{{ID:dataset,Type:"FILESYSTEM",Pool:"terabeckup-ci",Mountpoint:ptr(source),Locked:ptr(false),Encrypted:ptr(false)}})
		case "pool.query":
			p:=goodPool();p.Name="terabeckup-ci";_ = reply(conn,req.ID,[]Pool{p})
		case "alert.list":
			_ = reply(conn,req.ID,[]StorageAlert{})
		case "pool.snapshot.create":
			if len(req.Params)!=1||snap.ID!=""{return}
			p,ok:=req.Params[0].(map[string]any);if !ok{return}
			name,ok:=p["name"].(string)
			if !ok||!ownedName.MatchString(name)||p["dataset"]!=dataset||p["recursive"]!=false{return}
			path:=filepath.Join(source,".zfs","snapshot",name)
			b,err:=os.ReadFile(live);if err!=nil{return}
			if err:=os.MkdirAll(path,0700);err!=nil{return}
			if err:=os.WriteFile(filepath.Join(path,"note.txt"),b,0600);err!=nil{return}
			// A live-data fallback would now return incorrect bytes.
			if err:=os.WriteFile(live,[]byte(fmt.Sprintf("after-snapshot-%d",creates+1)),0600);err!=nil{return}
			creates++
			snap=Snapshot{ID:dataset+"@"+name,Dataset:dataset,Name:name,TXG:fmt.Sprint(creates)}
			_ = reply(conn,req.ID,snap)
		case "pool.snapshot.query":
			if snap.ID!=""{_ = reply(conn,req.ID,[]Snapshot{snap})}else{_ = reply(conn,req.ID,[]Snapshot{})}
		case "pool.snapshot.delete":
			if len(req.Params)!=2||snap.ID==""||req.Params[0]!=snap.ID{return}
			opts,ok:=req.Params[1].(map[string]any);if !ok||opts["recursive"]!=false||opts["defer"]!=false{return}
			if err:=os.RemoveAll(filepath.Join(source,".zfs","snapshot",snap.Name));err!=nil{return}
			snap=Snapshot{};deletes++
			_ = reply(conn,req.ID,true)
		}
	})
	client,err:=NewClient(connConfig);if err!=nil{t.Fatal(err)}
	root:=t.TempDir()
	password:=filepath.Join(root,"password")
	if err:=os.WriteFile(password,[]byte("test-only"),0600);err!=nil{t.Fatal(err)}
	restore:=filepath.Join(root,"restore");if err:=os.Mkdir(restore,0700);err!=nil{t.Fatal(err)}
	c:=repository.Config{ID:"test",Location:filepath.Join(root,"repo"),PasswordFile:password,SourceRoots:[]string{source},RestoreRoot:restore}
	manager,err:=repository.New(c,restic,"");if err!=nil{t.Fatal(err)}
	if err:=manager.EnableSnapshotOnly(source);err!=nil{t.Fatal(err)}
	stateDir:=filepath.Join(root,"state")
	s,err:=store.Open(stateDir);if err!=nil{t.Fatal(err)};defer s.Close()
	journal,err:=OpenJournal(stateDir);if err!=nil{t.Fatal(err)}
	r,err:=NewRunner(client,manager,journal,c.ID,selection);if err!=nil{t.Fatal(err)}
	r.verify=func(path,identity string)error{
		if path==source&&identity==dataset{return nil}
		mu.Lock();defer mu.Unlock()
		if snap.ID==""||identity!=snap.ID||path!=filepath.Join(source,".zfs","snapshot",snap.Name){return ErrMount}
		info,err:=os.Stat(path);if err!=nil||!info.IsDir(){return ErrMount}
		return nil
	}
	ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
	e:=engine.New(s,map[string]engine.Runner{c.ID:r})
	done:=make(chan error,1);ready:=make(chan struct{})
	go func(){done<-e.ServeReady(ctx,10*time.Millisecond,ready)}()
	select{case <-ready:case err:=<-done:t.Fatal(err);case <-ctx.Done():t.Fatal(ctx.Err())}
	defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
	run:=func(spec store.Spec)store.Job{
		t.Helper()
		spec.Repository=c.ID
		j,err:=s.Enqueue(ctx,spec);if err!=nil{t.Fatal(err)}
		for ctx.Err()==nil{
			j,err=s.Get(ctx,j.ID);if err!=nil{t.Fatal(err)}
			if j.State==store.Succeeded{return j}
			if j.State!=store.Queued&&j.State!=store.Running{t.Fatalf("job failed: %+v",j)}
			time.Sleep(25*time.Millisecond)
		}
		t.Fatal("job timed out");return j
	}
	run(store.Spec{Kind:store.Init})
	for i,want:=range []string{"before-v1","before-v2"}{
		if err:=os.WriteFile(live,[]byte(want),0600);err!=nil{t.Fatal(err)}
		b:=run(store.Spec{Kind:store.Backup,Source:source})
		if !store.ValidSnapshot(b.OutputSnapshot){t.Fatal("no confirmed Restic snapshot")}
		target:=filepath.Join(restore,fmt.Sprintf("v%d",i+1))
		run(store.Spec{Kind:store.Restore,Snapshot:b.OutputSnapshot,Target:target})
		got,err:=os.ReadFile(filepath.Join(target,"note.txt"));if err!=nil||string(got)!=want{t.Fatalf("restored %q want %q: %v",got,want,err)}
		now,err:=os.ReadFile(live);if err!=nil||!strings.HasPrefix(string(now),"after-snapshot-"){t.Fatal("live data not mutated",err)}
	}
	run(store.Spec{Kind:store.Check})
	mu.Lock();defer mu.Unlock()
	if creates!=2||deletes!=2||snap.ID!=""{t.Fatal("unexpected snapshot lifecycle",creates,deletes,snap.ID)}
	if pending,err:=journal.List();err!=nil||len(pending)!=0{t.Fatal(pending,err)}
}
