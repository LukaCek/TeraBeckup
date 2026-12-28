package truenas

import (
 "bytes"
 "context"
 "errors"
 "syscall"
 "io"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "testing"

 "github.com/LukaCek/TeraBeckup/internal/repository"
 "github.com/LukaCek/TeraBeckup/internal/store"
)

// This test uses real OpenZFS, actual Linux mountinfo and the real Restic
// binary inside the app container. No mock mount verifier is used.
func TestRealZFSContainerRoundTrip(t *testing.T) {
 source:=os.Getenv("TRUENAS_REAL_ZFS_SOURCE")
 if source=="" {t.Skip("requires isolated real ZFS CI fixture")}
 dataset:=os.Getenv("TRUENAS_REAL_ZFS_DATASET")
 name:=os.Getenv("TRUENAS_REAL_ZFS_SNAPSHOT")
 if !strings.HasPrefix(dataset,"tbci_")||!validDataset(dataset)||source!="/mnt/"+dataset||!ownedName.MatchString(name){t.Fatal("not a disposable CI fixture")}
 if os.Geteuid()==0{t.Fatal("must run as nonroot")}
 snap:=filepath.Join(source,".zfs","snapshot",name)
 if err:=verifyLocalMount(source,dataset);err!=nil{t.Fatalf("live read-only mount: %v",err)}
 if err:=verifyLocalMount(snap,dataset+"@"+name);err!=nil{t.Fatalf("real snapshot mount: %v",err)}
 // The fixture contains a world-writable synthetic directory. Even there,
 // the snapshot filesystem must reject a write with EROFS, not merely EACCES.
 probe:=filepath.Join(snap,"write-probe","must-not-exist")
 f,err:=os.OpenFile(probe,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err==nil{f.Close();t.Fatal("snapshot unexpectedly writable")}
 if !errors.Is(err,syscall.EROFS){t.Fatalf("expected EROFS, got %v",err)}
 live,err:=os.ReadFile(filepath.Join(source,"note.txt"));if err!=nil||string(live)!="after-snapshot\n"{t.Fatal("unexpected live data",err)}
 before,err:=os.ReadFile(filepath.Join(snap,"note.txt"));if err!=nil||string(before)!="before-snapshot\n"{t.Fatal("unexpected snapshot data",err)}
 restic,err:=exec.LookPath("restic");if err!=nil{t.Fatal(err)}
 root:=t.TempDir()
 password:=filepath.Join(root,"password")
 if err:=os.WriteFile(password,[]byte("synthetic-CI-only"),0600);err!=nil{t.Fatal(err)}
 restore:=filepath.Join(root,"restore");if err:=os.Mkdir(restore,0700);err!=nil{t.Fatal(err)}
 c:=repository.Config{ID:"zfs-ci",Location:filepath.Join(root,"repo"),PasswordFile:password,SourceRoots:[]string{source},RestoreRoot:restore}
 m,err:=repository.New(c,restic,"");if err!=nil{t.Fatal(err)}
 if err:=m.EnableSnapshotOnly(source);err!=nil{t.Fatal(err)}
 ctx:=context.Background()
 j:=store.Job{ID:1,State:store.Running,Spec:store.Spec{Repository:c.ID,Kind:store.Init}}
 if err:=m.Run(ctx,j,nil);err!=nil{t.Fatal(err)}
 j.Spec.Kind=store.Backup;j.Spec.Source=source
 if err:=m.Run(ctx,j,nil);err==nil{t.Fatal("live backup accepted")}
 summary:=&summaryDetector{}
 var out bytes.Buffer
 if err:=m.RunSnapshot(ctx,j,snap,io.MultiWriter(&out,summary));err!=nil{t.Fatalf("backup: %v %s",err,out.String())}
 if !store.ValidSnapshot(summary.id){t.Fatal("missing snapshot ID")}
 target:=filepath.Join(restore,"v1")
 j.ID=2;j.Spec=store.Spec{Repository:c.ID,Kind:store.Restore,Snapshot:summary.id,Target:target}
 if err:=m.Run(ctx,j,nil);err!=nil{t.Fatal(err)}
 got,err:=os.ReadFile(filepath.Join(target,"note.txt"));if err!=nil||!bytes.Equal(got,before){t.Fatalf("restore mismatch: %q %v",got,err)}
 j.ID=3;j.Spec=store.Spec{Repository:c.ID,Kind:store.Check}
 if err:=m.Run(ctx,j,nil);err!=nil{t.Fatal(err)}
 // Emergency uses another explicitly mounted disposable readonly dataset.
 // Its source is not part of the ordinary snapshot lifecycle.
 rescue:=os.Getenv("TRUENAS_REAL_ZFS_RESCUE")
 rescueID:=strings.SplitN(dataset,"/",2)[0]+"/rescue"
 if rescue!="/mnt/"+rescueID{t.Fatal("missing disposable emergency fixture")}
 if err:=verifyEmergencyMount(rescue,rescueID);err!=nil{t.Fatalf("rescue live mount not read-only: %v",err)}
 f,err=os.OpenFile(filepath.Join(rescue,"write-probe","must-not-exist"),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if err==nil{f.Close();t.Fatal("rescue live bind unexpectedly writable")}
 if !errors.Is(err,syscall.EROFS){t.Fatal("rescue bind must return EROFS",err)}
 if err=m.EnableEmergencySources([]string{rescue});err!=nil{t.Fatal(err)}
 j.ID=4;j.Spec=store.Spec{Repository:c.ID,Kind:store.Backup,Source:rescue,EmergencyPoolGUID:"123"}
 if err=m.Run(ctx,j,nil);err==nil{t.Fatal("ordinary runner accepted rescue")}
 partial:=&summaryDetector{}
 err=m.RunEmergency(ctx,j,partial)
 var classified interface{JobResultCode()string}
 if !errors.As(err,&classified)||classified.JobResultCode()!="emergency_partial_snapshot"||!store.ValidSnapshot(partial.id){t.Fatal("partial snapshot not confirmed",err,partial.id)}
 recovered:=filepath.Join(restore,"emergency")
 j.ID=5;j.Spec=store.Spec{Repository:c.ID,Kind:store.Restore,Snapshot:partial.id,Target:recovered}
 if err=m.Run(ctx,j,nil);err!=nil{t.Fatal(err)}
 readable,err:=os.ReadFile(filepath.Join(recovered,"readable.txt"))
 if err!=nil||string(readable)!="readable emergency file\n"{t.Fatal("rescue restore mismatch",err)}
 if _,err=os.Stat(filepath.Join(recovered,"unreadable.txt"));!os.IsNotExist(err){t.Fatal("unexpected unreadable file",err)}

}
