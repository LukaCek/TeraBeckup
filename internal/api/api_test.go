package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/engine"
	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)
const testToken="0123456789abcdef0123456789abcdef0123456789abcdef"
type fixture struct{
	s *store.Store
	m *repository.Manager
	c repository.Config
	h http.Handler
}
func setup(t *testing.T,binary string)fixture{
	t.Helper()
	root:=t.TempDir()
	c:=repository.Config{ID:"test",Location:filepath.Join(root,"repo"),PasswordFile:filepath.Join(root,"password"),SourceRoots:[]string{filepath.Join(root,"source")},RestoreRoot:filepath.Join(root,"restore")}
	for _,p:=range []string{c.SourceRoots[0],c.RestoreRoot}{if err:=os.Mkdir(p,0700);err!=nil{t.Fatal(err)}}
	if err:=os.WriteFile(c.PasswordFile,[]byte("only-test-password"),0600);err!=nil{t.Fatal(err)}
	s,err:=store.Open(filepath.Join(root,"state"));if err!=nil{t.Fatal(err)};t.Cleanup(func(){s.Close()})
	m,err:=repository.New(c,binary,"");if err!=nil{t.Fatal(err)}
	h,err:=New(s,map[string]*repository.Manager{"test":m},testToken);if err!=nil{t.Fatal(err)}
	return fixture{s:s,m:m,c:c,h:h}
}
func request(t *testing.T,h http.Handler,method,path,token,body string,want int)[]byte{
	t.Helper()
	r:=httptest.NewRequest(method,path,strings.NewReader(body))
	if token!=""{r.Header.Set("Authorization","Bearer "+token)}
	r.Header.Set("Content-Type","application/json")
	w:=httptest.NewRecorder();h.ServeHTTP(w,r)
	if w.Code!=want{t.Fatalf("%s %s: %d want %d: %s",method,path,w.Code,want,w.Body.String())}
	return w.Body.Bytes()
}
func TestAPIValidation(t *testing.T){
	f:=setup(t,"/usr/bin/restic")
	request(t,f.h,"GET","/v1/jobs","","",401)
	request(t,f.h,"GET","/v1/jobs","wrong","",401)
	out:=request(t,f.h,"GET","/v1/repositories",testToken,"",200)
	if bytes.Contains(out,[]byte("password"))||bytes.Contains(out,[]byte(f.c.Location)){t.Fatal("secret/config path leaked")}
	request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"test","kind":"exec"}`,400)
	request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"test","kind":"backup","source":"/etc"}`,400)
	request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"test","kind":"check","args":["--remove-all"]}`,400)
	request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"test","kind":"check"} {}`,400)
	request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"missing","kind":"check"}`,404)
	out=request(t,f.h,"POST","/v1/jobs",testToken,`{"repository":"test","kind":"check"}`,202)
	var j store.Job;if err:=json.Unmarshal(out,&j);err!=nil{t.Fatal(err)}
	request(t,f.h,"POST",fmt.Sprintf("/v1/jobs/%d/cancel",j.ID),testToken,"",202)
	out=request(t,f.h,"GET",fmt.Sprintf("/v1/jobs/%d",j.ID),testToken,"",200)
	if err:=json.Unmarshal(out,&j);err!=nil||j.State!=store.Canceled{t.Fatal(j,err)}
	request(t,f.h,"POST","/v1/repositories/test/recovery-check",testToken,`{"confirmed":false}`,400)
	request(t,f.h,"POST","/v1/repositories/test/recovery-check",testToken,`{"confirmed":true}`,409)
	sched:=store.Schedule{ID:"daily",Repository:"test",Source:f.c.SourceRoots[0],IntervalMS:3600000,NextDueMS:time.Now().Add(time.Hour).UnixMilli(),Enabled:true}
	b,_:=json.Marshal(sched)
	request(t,f.h,"PUT","/v1/schedules/daily",testToken,string(b),200)
	request(t,f.h,"GET","/v1/schedules",testToken,"",200)
}
func TestAPIResticRoundTrip(t *testing.T){
	binary,err:=exec.LookPath("restic")
	if err!=nil{if os.Getenv("REQUIRE_RESTIC")=="1"{t.Fatal(err)};t.Skip("restic not installed")}
	f:=setup(t,binary)
	want:=[]byte("api round trip\n")
	if err:=os.WriteFile(filepath.Join(f.c.SourceRoots[0],"test.txt"),want,0600);err!=nil{t.Fatal(err)}
	ctx,cancel:=context.WithCancel(context.Background())
	e:=engine.New(f.s,map[string]engine.Runner{"test":f.m})
	ready:=make(chan struct{});done:=make(chan error,1);go func(){done<-e.ServeReady(ctx,10*time.Millisecond,ready)}()
	select{case <-ready:case err:=<-done:cancel();t.Fatal(err);case <-time.After(5*time.Second):cancel();t.Fatal("not ready")}
	defer func(){cancel();if err:=<-done;err!=nil{t.Error(err)}}()
	server:=httptest.NewServer(f.h);defer server.Close()
	client:=&http.Client{Timeout:5*time.Second}
	call:=func(method,path string,body []byte,wantStatus int)[]byte{
		t.Helper();r,err:=http.NewRequest(method,server.URL+path,bytes.NewReader(body));if err!=nil{t.Fatal(err)}
		r.Header.Set("Authorization","Bearer "+testToken);r.Header.Set("Content-Type","application/json")
		resp,err:=client.Do(r);if err!=nil{t.Fatal(err)};defer resp.Body.Close()
		data,err:=io.ReadAll(resp.Body);if err!=nil||resp.StatusCode!=wantStatus{t.Fatalf("%s %s: %d %s %v",method,path,resp.StatusCode,data,err)};return data
	}
	run:=func(spec store.Spec)store.Job{
		t.Helper();b,_:=json.Marshal(spec);var j store.Job
		if err:=json.Unmarshal(call("POST","/v1/jobs",b,202),&j);err!=nil{t.Fatal(err)}
		deadline:=time.Now().Add(45*time.Second)
		for time.Now().Before(deadline){
			if err:=json.Unmarshal(call("GET",fmt.Sprintf("/v1/jobs/%d",j.ID),nil,200),&j);err!=nil{t.Fatal(err)}
			if j.State==store.Succeeded{return j}
			if j.State!=store.Queued&&j.State!=store.Running{t.Fatalf("job failed: %+v",j)}
			time.Sleep(50*time.Millisecond)
		}
		t.Fatal("job timed out");return j
	}
	run(store.Spec{Repository:"test",Kind:store.Init})
	j:=run(store.Spec{Repository:"test",Kind:store.Backup,Source:f.c.SourceRoots[0]})
	if !store.ValidSnapshot(j.OutputSnapshot){t.Fatalf("invalid backup snapshot: %+v",j)}
	request(t,f.h,"GET","/v1/repositories/test/snapshots","","",401)
	var before store.SnapshotCatalog
	if err:=json.Unmarshal(call("GET","/v1/repositories/test/snapshots",nil,200),&before);err!=nil||before.JobID!=0||len(before.Entries)!=0{t.Fatal(before,err)}
	catalogJob:=run(store.Spec{Repository:"test",Kind:store.Catalog})
	var catalog store.SnapshotCatalog
	if err:=json.Unmarshal(call("GET","/v1/repositories/test/snapshots",nil,200),&catalog);err!=nil||catalog.JobID!=catalogJob.ID||len(catalog.Entries)!=1||catalog.Entries[0].ID!=j.OutputSnapshot{t.Fatal(catalog,err)}
	target:=filepath.Join(f.c.RestoreRoot,"new")
	run(store.Spec{Repository:"test",Kind:store.Restore,Snapshot:catalog.Entries[0].ID,Target:target})
	got,err:=os.ReadFile(filepath.Join(target,strings.TrimPrefix(f.c.SourceRoots[0],"/"),"test.txt"));if err!=nil||!bytes.Equal(got,want){t.Fatalf("restore: %q %v",got,err)}
	run(store.Spec{Repository:"test",Kind:store.Check})
}

func TestTrueNASReadOnlyRoutes(t *testing.T){
	f:=setup(t,"/usr/bin/restic")
	h,err:=New(f.s,map[string]*repository.Manager{"test":f.m},testToken,truenas.NewInventory(nil,nil,nil));if err!=nil{t.Fatal(err)}
	request(t,h,"GET","/v1/truenas/pending","","",401)
	out:=request(t,h,"GET","/v1/truenas/pending",testToken,"",200)
	if strings.TrimSpace(string(out))!="[]"{t.Fatal(string(out))}
	request(t,h,"POST","/v1/truenas/pending",testToken,`{}`,405)
	request(t,f.h,"GET","/v1/truenas/pending",testToken,"",404)
}

func TestDashboardJobAndScheduleSafety(t *testing.T){
 f:=setup(t,"/usr/bin/restic")
 spec:=store.Spec{Repository:"test",Kind:store.Backup,Source:f.c.SourceRoots[0]}
 raw,_:=json.Marshal(spec)
 request(t,f.h,"POST","/v1/jobs","",string(raw),401)
 var j store.Job
 if err:=json.Unmarshal(request(t,f.h,"POST","/v1/jobs",testToken,string(raw),202),&j);err!=nil||j.State!=store.Queued{t.Fatal(j,err)}
 s:=store.Schedule{ID:"photos",Repository:"test",Source:spec.Source,IntervalMS:86400000,NextDueMS:time.Now().Add(time.Hour).UnixMilli(),Enabled:false}
 b,_:=json.Marshal(s)
 request(t,f.h,"PUT","/v1/schedules/photos","",string(b),401)
 request(t,f.h,"PUT","/v1/schedules/photos",testToken,string(b),200)
 s.Enabled=true;s.Source="/etc";b,_=json.Marshal(s)
 request(t,f.h,"PUT","/v1/schedules/photos",testToken,string(b),400)
 s.Source=spec.Source;b,_=json.Marshal(s)
 request(t,f.h,"PUT","/v1/schedules/photos",testToken,string(b),200)
 s.Enabled=false;b,_=json.Marshal(s)
 request(t,f.h,"PUT","/v1/schedules/photos",testToken,string(b),200)
 got,err:=f.s.Get(context.Background(),j.ID)
 if err!=nil||got.State!=store.Queued{t.Fatal("schedule change must not cancel jobs",got,err)}
 request(t,f.h,"POST",fmt.Sprintf("/v1/jobs/%d/cancel",j.ID),testToken,"",202)
}
