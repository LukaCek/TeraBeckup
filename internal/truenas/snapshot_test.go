package truenas

import(
	"context"
	"errors"
	"path/filepath"
	"os"
	"testing"

	"github.com/gorilla/websocket"
)

func TestSnapshotLifecycleRPC(t *testing.T){
	name,err:=newSnapshotName(42);if err!=nil{t.Fatal(err)}
	s:=Snapshot{ID:"tank/photos@"+name,Dataset:"tank/photos",Name:name,TXG:"123"}
	// Each connection handles exactly one request; use a channel to serialize
	// fake state between connection handler goroutines.
	state:=make(chan bool,1);state<-false
	c:=mockTLS(t,func(conn *websocket.Conn){
		if !login(conn){return}
		var req rpcRequest;if conn.ReadJSON(&req)!=nil{return}
		exists:=<-state;defer func(){state<-exists}()
		switch req.Method{
		case "pool.snapshot.create":
			if len(req.Params)!=1{return}
			p:=req.Params[0].(map[string]any)
			if p["dataset"]!=s.Dataset||p["name"]!=name||p["recursive"]!=false{return}
			exists=true;_ = reply(conn,req.ID,s)
		case "pool.snapshot.query":
			if exists{_ = reply(conn,req.ID,[]Snapshot{s})}else{_ = reply(conn,req.ID,[]Snapshot{})}
		case "pool.snapshot.delete":
			if len(req.Params)!=2||req.Params[0]!=s.ID{return}
			opts:=req.Params[1].(map[string]any)
			if opts["recursive"]!=false||opts["defer"]!=false{return}
			exists=false;_ = reply(conn,req.ID,true)
		}
	})
	client,err:=NewClient(c);if err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	created,err:=client.createSnapshot(ctx,s.Dataset,name);if err!=nil||created!=s{t.Fatal(created,err)}
	wrong:=created;wrong.TXG="different"
	if err:=client.deleteCreated(ctx,wrong);err==nil{t.Fatal("mismatched transaction group deleted")}
	if err:=client.deleteCreated(ctx,created);err!=nil{t.Fatal(err)}
	if _,ok,err:=client.findSnapshot(ctx,s.Dataset,name);err!=nil||ok{t.Fatal(ok,err)}
	if _,err:=client.createSnapshot(ctx,s.Dataset,"someone-elses-snapshot");err==nil{t.Fatal("foreign name accepted")}
}

func TestDurableIntent(t *testing.T){
	dir:=filepath.Join(t.TempDir(),"state")
	if err:=os.Mkdir(dir,0700);err!=nil{t.Fatal(err)}
	j,err:=OpenJournal(dir);if err!=nil{t.Fatal(err)}
	name,err:=newSnapshotName(9);if err!=nil{t.Fatal(err)}
	i:=Intent{Repository:"test",JobID:9,Dataset:"tank/photos",Name:name}
	if err:=j.Begin(i);err!=nil{t.Fatal(err)}
	if err:=j.Begin(i);!errors.Is(err,ErrPending){t.Fatal(err)}
	j,err=OpenJournal(dir);if err!=nil{t.Fatal(err)}
	got,ok,err:=j.Pending("test");if err!=nil||!ok||got!=i{t.Fatal(got,ok,err)}
	bad:=i;bad.JobID=10
	if err:=j.clear(bad);!errors.Is(err,ErrPending){t.Fatal(err)}
	if err:=j.clear(i);err!=nil{t.Fatal(err)}
	if _,ok,err:=j.Pending("test");ok||err!=nil{t.Fatal(ok,err)}
	path,_:=j.path("test");if err:=os.WriteFile(path,[]byte("{"),0600);err!=nil{t.Fatal(err)}
	if _,ok,err:=j.Pending("test");!ok||!errors.Is(err,ErrPending){t.Fatal(ok,err)}
}
