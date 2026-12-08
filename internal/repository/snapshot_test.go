package repository

import(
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

// This verifies Restic's relative source tree and stable parent identity with
// ordinary synthetic directories. Real ZFS mount checks are separate.
func TestSnapshotOnlyResticRoundTrip(t *testing.T){
	binary,err:=exec.LookPath("restic");if err!=nil{if os.Getenv("REQUIRE_RESTIC")=="1"{t.Fatal(err)};t.Skip("restic not installed")}
	c:=fixture(t);m,err:=New(c,binary,"");if err!=nil{t.Fatal(err)}
	root:=c.SourceRoots[0]
	if err:=m.EnableSnapshotOnly(root);err!=nil{t.Fatal(err)}
	ctx:=context.Background()
	if err:=m.Run(ctx,job(c,store.Init,1),nil);err!=nil{t.Fatal(err)}
	b:=job(c,store.Backup,2);b.Spec.Source=root
	if err:=m.Run(ctx,b,nil);err==nil{t.Fatal("live backup accepted")}
	for i,name:=range []string{"terabeckup-2-aaaaaaaaaaaaaaaaaaaaaaaa","terabeckup-3-bbbbbbbbbbbbbbbbbbbbbbbb"}{
		path:=filepath.Join(root,".zfs","snapshot",name)
		if err:=os.MkdirAll(path,0700);err!=nil{t.Fatal(err)}
		if err:=os.WriteFile(filepath.Join(path,"note.txt"),[]byte(name),0600);err!=nil{t.Fatal(err)}
		b.ID=int64(i+2)
		var out bytes.Buffer
		if err:=m.RunSnapshot(ctx,b,path,&out);err!=nil{t.Fatalf("%v %s",err,out.String())}
	}
	cmd:=exec.Command(binary,"--repo",c.Location,"--password-file",c.PasswordFile,"snapshots","--json")
	out,err:=cmd.Output();if err!=nil{t.Fatal(err)}
	var snaps []struct{ID string `json:"id"`;Hostname string `json:"hostname"`;Parent string `json:"parent"`}
	if err:=json.Unmarshal(out,&snaps);err!=nil{t.Fatal(err)}
	if len(snaps)!=2||snaps[0].Hostname!=snaps[1].Hostname{t.Fatalf("unstable identity %s",out)}
	// Find the second snapshot by parent rather than relying on ordering.
	var latest string
	for _,s:=range snaps{if s.Parent!=""{latest=s.ID}}
	if latest==""{t.Fatalf("no parent %s",out)}
	r:=job(c,store.Restore,4);r.Spec.Snapshot=latest;r.Spec.Target=filepath.Join(c.RestoreRoot,"new")
	if err:=m.Run(ctx,r,nil);err!=nil{t.Fatal(err)}
	got,err:=os.ReadFile(filepath.Join(r.Spec.Target,"note.txt"));if err!=nil||!strings.HasPrefix(string(got),"terabeckup-3-"){t.Fatal(string(got),err)}
}
