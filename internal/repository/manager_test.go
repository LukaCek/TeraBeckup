package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

func fixture(t *testing.T) Config {
	t.Helper()
	root:=t.TempDir()
	c:=Config{ID:"test",Location:filepath.Join(root,"repo"),PasswordFile:filepath.Join(root,"password"),SourceRoots:[]string{filepath.Join(root,"source")},RestoreRoot:filepath.Join(root,"restore")}
	for _,p:=range []string{c.SourceRoots[0],c.RestoreRoot}{if err:=os.Mkdir(p,0700);err!=nil{t.Fatal(err)}}
	if err:=os.WriteFile(c.PasswordFile,[]byte("test-only-password\n"),0600);err!=nil{t.Fatal(err)}
	return c
}

func job(c Config,kind store.Kind,id int64) store.Job {
	return store.Job{ID:id,State:store.Running,Spec:store.Spec{Repository:c.ID,Kind:kind}}
}

func TestArgumentsAndSafety(t *testing.T){
	c:=fixture(t)
	c.Location="rclone:terabox:TeraBackup-POC/engine-test"
	c.RcloneConfig=filepath.Join(filepath.Dir(c.PasswordFile),"rclone.conf")
	if err:=os.WriteFile(c.RcloneConfig,[]byte("[terabox]\ntype=terabox\n"),0600);err!=nil{t.Fatal(err)}
	m,err:=New(c,"/usr/bin/restic","/usr/local/bin/rclone");if err!=nil{t.Fatal(err)}
	j:=job(c,store.Backup,1);j.Spec.Source=c.SourceRoots[0]
	args,err:=m.arguments(j);if err!=nil{t.Fatal(err)}
	s:=strings.Join(args," ")
	for _,want:=range []string{"rclone.connections=1","--host terabeckup-test","--tag job-1","--password-file "+c.PasswordFile}{if !strings.Contains(s,want){t.Fatalf("missing %s: %v",want,args)}}
	if strings.Contains(s,"test-only-password"){t.Fatal("secret in args")}
	p,err:=m.arguments(job(c,store.Prune,2));if err!=nil{t.Fatal(err)}
	if !strings.Contains(strings.Join(p," "),"rclone.connections=2")||p[len(p)-1]!="--dry-run"{t.Fatal(p)}
	j.Spec.Source=filepath.Dir(c.SourceRoots[0]);if _,err:=m.arguments(j);err==nil{t.Fatal("accepted outside source")}
	link:=filepath.Join(c.SourceRoots[0],"escape");if err:=os.Symlink(c.RestoreRoot,link);err!=nil{t.Fatal(err)}
	j.Spec.Source=link;if _,err:=m.arguments(j);err==nil{t.Fatal("accepted symlink")}
	r:=job(c,store.Restore,3);r.Spec.Snapshot=strings.Repeat("a",64);r.Spec.Target=c.RestoreRoot
	if _,err:=m.arguments(r);err==nil{t.Fatal("accepted existing root")}
	r.Spec.Target=filepath.Join(c.SourceRoots[0],"outside");if _,err:=m.arguments(r);err==nil{t.Fatal("accepted outside target")}
	r.Spec.Target=filepath.Join(c.RestoreRoot,"new");if args,err:=m.arguments(r);err!=nil||!strings.Contains(strings.Join(args," ")," --verify"){t.Fatalf("restore verification missing: %v %v",args,err)}
	if err:=os.Chmod(c.PasswordFile,0644);err!=nil{t.Fatal(err)}
	if _,err:=m.arguments(job(c,store.Check,4));err==nil{t.Fatal("accepted public password file")}
}

func TestLocalResticRoundTrip(t *testing.T){
	binary,err:=exec.LookPath("restic")
	if err!=nil{if os.Getenv("REQUIRE_RESTIC")=="1"{t.Fatal(err)};t.Skip("restic not installed")}
	c:=fixture(t)
	m,err:=New(c,binary,"");if err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	run:=func(j store.Job){t.Helper();var out bytes.Buffer;if err:=m.Run(ctx,j,&out);err!=nil{t.Fatalf("%s: %v\n%s",j.Spec.Kind,err,out.String())}}
	run(job(c,store.Init,1))
	want:=[]byte("exact backup content\n")
	if err:=os.WriteFile(filepath.Join(c.SourceRoots[0],"note.txt"),want,0600);err!=nil{t.Fatal(err)}
	b:=job(c,store.Backup,2);b.Spec.Source=c.SourceRoots[0];run(b)
	cmd:=exec.Command(binary,"--repo",c.Location,"--password-file",c.PasswordFile,"snapshots","--json")
	out,err:=cmd.Output();if err!=nil{t.Fatal(err)}
	var snapshots []struct{ID string `json:"id"`;Hostname string `json:"hostname"`}
	if err:=json.Unmarshal(out,&snapshots);err!=nil{t.Fatal(err)}
	if len(snapshots)!=1||snapshots[0].Hostname!="terabeckup-test"{t.Fatalf("snapshots: %s",out)}
	run(job(c,store.Check,3))
	r:=job(c,store.Restore,4);r.Spec.Snapshot=snapshots[0].ID;r.Spec.Target=filepath.Join(c.RestoreRoot,"job-4");run(r)
	got,err:=os.ReadFile(filepath.Join(r.Spec.Target,strings.TrimPrefix(c.SourceRoots[0],"/"),"note.txt"))
	if err!=nil||!bytes.Equal(got,want){t.Fatalf("restore: %q %v",got,err)}
	run(job(c,store.Prune,5))
}
