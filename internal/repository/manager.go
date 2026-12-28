// Package repository maps typed jobs to a small, fixed Restic command set.
// Its configuration is trusted local administrator input, not an API payload.
package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

var (
	ErrUnsafePath = errors.New("path outside approved directories or not canonical")
	ErrConfig = errors.New("invalid repository configuration")
	ErrJob = errors.New("invalid repository job")
	idPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")
	folderPattern = regexp.MustCompile("^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$")
	snapshotNamePattern = regexp.MustCompile("^terabeckup-[1-9][0-9]*-[a-f0-9]{24}$")
)

type Config struct {
	ID string `json:"id"`
	Location string `json:"location"` // absolute local path or rclone:terabox:folder
	PasswordFile string `json:"password_file"`
	RcloneConfig string `json:"rclone_config,omitempty"`
	RestoreOnly bool `json:"restore_only,omitempty"`
	SourceRoots []string `json:"source_roots"`
	RestoreRoot string `json:"restore_root"`
}

type Manager struct {
	config Config
	restic string
	rclone string
	remote bool
	grace time.Duration
	snapshotOnly bool
	emergencySources map[string]bool
}

func cleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path)==path && path!="/" && !strings.ContainsRune(path,0)
}

func contains(root,path string) bool {
	rel,err:=filepath.Rel(root,path)
	return err==nil && rel!=".." && !strings.HasPrefix(rel,".."+string(filepath.Separator))
}

func overlaps(a,b string) bool { return contains(a,b)||contains(b,a) }

// Reject symlink aliases. This is a conservative path check, not a sandbox;
// production must also enforce read-only source mounts and isolated restore roots.
func existingDir(path string) error {
	if !cleanAbsolute(path) { return ErrUnsafePath }
	real,err:=filepath.EvalSymlinks(path)
	if err!=nil { return err }
	if real!=path { return ErrUnsafePath }
	info,err:=os.Stat(path)
	if err!=nil { return err }
	if !info.IsDir() { return ErrUnsafePath }
	return nil
}

func privateFile(path string) error {
	if !cleanAbsolute(path) { return ErrConfig }
	real,err:=filepath.EvalSymlinks(path)
	if err!=nil { return err }
	if real!=path { return ErrConfig }
	info,err:=os.Lstat(path)
	if err!=nil { return err }
	if !info.Mode().IsRegular()||info.Mode().Perm()&0077!=0||info.Size()==0 { return ErrConfig }
	return nil
}

func newDirPath(path string) error {
	if !cleanAbsolute(path) { return ErrUnsafePath }
	if err:=existingDir(filepath.Dir(path));err!=nil { return err }
	_,err:=os.Lstat(path)
	if err==nil { return errors.New("restore destination must not exist") }
	if !errors.Is(err,os.ErrNotExist) { return err }
	return nil
}

func New(config Config,restic,rclone string) (*Manager,error) {return newManager(config,restic,rclone,false)}
// The normal source may be unavailable in emergency-only mode; its exact
// path is still validated and all rescue mounts are checked at execution.
func NewForEmergency(config Config,restic,rclone string)(*Manager,error){return newManager(config,restic,rclone,true)}
func newManager(config Config,restic,rclone string,emergencyOnly bool) (*Manager,error) {
	if !idPattern.MatchString(config.ID)||!cleanAbsolute(restic)||(len(config.SourceRoots)==0&&!config.RestoreOnly)||(len(config.SourceRoots)!=0&&config.RestoreOnly) { return nil,ErrConfig }
	config.SourceRoots=append([]string(nil),config.SourceRoots...)
	if err:=privateFile(config.PasswordFile);err!=nil{return nil,fmt.Errorf("password file: %w",err)}
	if err:=existingDir(config.RestoreRoot);err!=nil{return nil,fmt.Errorf("restore root: %w",err)}
	remote:=strings.HasPrefix(config.Location,"rclone:terabox:")
	if remote {
		if !folderPattern.MatchString(strings.TrimPrefix(config.Location,"rclone:terabox:"))||!cleanAbsolute(rclone){return nil,ErrConfig}
		if err:=privateFile(config.RcloneConfig);err!=nil{return nil,fmt.Errorf("rclone config: %w",err)}
	} else {
		if config.RcloneConfig!=""||!cleanAbsolute(config.Location){return nil,ErrConfig}
		if err:=existingDir(filepath.Dir(config.Location));err!=nil{return nil,err}
		if _,err:=os.Lstat(config.Location);err==nil{
			if err:=existingDir(config.Location);err!=nil{return nil,err}
		}else if !errors.Is(err,os.ErrNotExist){return nil,err}
		if overlaps(config.Location,config.RestoreRoot)||contains(config.Location,config.PasswordFile){return nil,ErrConfig}
	}
	if contains(config.RestoreRoot,config.PasswordFile)||(remote&&contains(config.RestoreRoot,config.RcloneConfig)){return nil,ErrConfig}
	for _,root:=range config.SourceRoots{
		if emergencyOnly{if !cleanAbsolute(root){return nil,ErrUnsafePath}}else if err:=existingDir(root);err!=nil{return nil,err}
		if overlaps(root,config.RestoreRoot)||contains(root,config.PasswordFile)||(remote&&contains(root,config.RcloneConfig))||(!remote&&overlaps(root,config.Location)){return nil,ErrConfig}
	}
	return &Manager{config:config,restic:restic,rclone:rclone,remote:remote,grace:10*time.Second},nil
}

func (m *Manager) ID() string { return m.config.ID }

// arguments validates every job again immediately before execution. No arbitrary
// options, shell expansion, force-unlock, forget or destructive prune are exposed.
func (m *Manager) arguments(j store.Job) ([]string,error) {
	if j.ID<=0||j.State!=store.Running||j.Spec.Repository!=m.config.ID||j.Spec.Validate()!=nil{return nil,ErrJob}
	if m.config.RestoreOnly && j.Spec.Kind!=store.Catalog && j.Spec.Kind!=store.Restore && j.Spec.Kind!=store.Check{return nil,ErrJob}
	if err:=privateFile(m.config.PasswordFile);err!=nil{return nil,err}
	if m.remote {
		if err:=privateFile(m.config.RcloneConfig);err!=nil{return nil,err}
	}else{
		if err:=existingDir(filepath.Dir(m.config.Location));err!=nil{return nil,err}
		if _,err:=os.Lstat(m.config.Location);err==nil{
			if err:=existingDir(m.config.Location);err!=nil{return nil,err}
		}else if !errors.Is(err,os.ErrNotExist){return nil,err}
	}
	args:=[]string{"--no-cache","--repo",m.config.Location,"--password-file",m.config.PasswordFile}
	if m.remote{
		connections:="1"
		if j.Spec.Kind==store.Prune{connections="2"}
		args=append(args,"-o","rclone.program="+m.rclone,"-o","rclone.connections="+connections,"-o","rclone.args=serve restic --stdio --transfers 1 --checkers 1")
	}
	switch j.Spec.Kind {
	case store.Init:
		return append(args,"init"),nil
	case store.Backup:
		approved:=false
		if j.Spec.EmergencyPoolGUID!="" {
			approved=m.snapshotOnly && m.emergencySources[j.Spec.Source]
		}else{
			if m.snapshotOnly && j.Spec.Source!=m.config.SourceRoots[0]{return nil,ErrUnsafePath}
			for _,root:=range m.config.SourceRoots{if contains(root,j.Spec.Source){approved=true;break}}
		}
		if !approved{return nil,ErrUnsafePath}
		if err:=existingDir(j.Spec.Source);err!=nil{return nil,err}
		return append(args,"backup","--json","--host","terabeckup-"+m.config.ID,"--tag",fmt.Sprintf("job-%d",j.ID),"--",j.Spec.Source),nil
	case store.Check:
		return append(args,"check","--read-data"),nil
	case store.Catalog:
		return append(args,"snapshots","--json"),nil
	case store.Restore:
		if j.Spec.Target==m.config.RestoreRoot||!contains(m.config.RestoreRoot,j.Spec.Target){return nil,ErrUnsafePath}
		if err:=newDirPath(j.Spec.Target);err!=nil{return nil,err}
		return append(args,"restore",j.Spec.Snapshot,"--target",j.Spec.Target,"--verify"),nil
	case store.Prune:
		return append(args,"prune","--dry-run"),nil
	default:
		return nil,ErrJob
	}
}

// Run signals Restic first so it can release its remote lock. After the
// grace period, it kills the process group. Canceled operations stay uncertain.
func (m *Manager) Run(ctx context.Context,j store.Job,output io.Writer) error {
	if j.Spec.EmergencyPoolGUID!=""||(m.snapshotOnly&&j.Spec.Kind==store.Backup){return errors.New("live backup forbidden for snapshot-only repository")}
	return m.run(ctx,j,output,"")
}

// EnableSnapshotOnly is called only at startup by trusted configuration. Once
// enabled, this manager cannot back up a live filesystem through Run.
func(m *Manager)EnableSnapshotOnly(source string)error{
	if len(m.config.SourceRoots)!=1||m.config.SourceRoots[0]!=source{return ErrConfig}
	m.snapshotOnly=true
	return nil
}

// RunSnapshot is internal to the trusted snapshot runner; that runner must
// attest the actual read-only ZFS mount identity before invoking this method.
func(m *Manager)RunSnapshot(ctx context.Context,j store.Job,path string,output io.Writer)error{
	if j.Spec.EmergencyPoolGUID!=""||!m.snapshotOnly||j.Spec.Kind!=store.Backup||j.Spec.Source!=m.config.SourceRoots[0]||filepath.Dir(path)!=filepath.Join(j.Spec.Source,".zfs","snapshot")||!snapshotNamePattern.MatchString(filepath.Base(path)){return ErrUnsafePath}
	if err:=existingDir(path);err!=nil{return err}
	return m.run(ctx,j,output,path)
}

func(m *Manager)run(ctx context.Context,j store.Job,output io.Writer,snapshotPath string,filter ...string)error{
	if err:=ctx.Err();err!=nil{return err}
	args,err:=m.arguments(j)
	if err!=nil{return err}
	if len(filter)>0{if len(filter)!=1||j.Spec.Kind!=store.Catalog||!store.ValidSnapshot(filter[0]){return ErrJob};args=append(args,filter[0])}
	if snapshotPath!=""{
		// Relative source tree; use a stable, dataset-specific host identity.
		// A unique ZFS name must not change the Restic parent grouping.
		digest:=sha256.Sum256([]byte(j.Spec.Source))
		host:="terabeckup-"+m.config.ID+"-"+hex.EncodeToString(digest[:16])
		args=args[:len(args)-len([]string{"backup","--json","--host","host","--tag","tag","--","source"})]
		args=append(args,"backup","--json","--host",host,"--group-by","host","--tag",fmt.Sprintf("job-%d",j.ID),"--tag","dataset-"+hex.EncodeToString(digest[:16]),"--one-file-system","--exclude",filepath.Join(snapshotPath,".zfs"),"--",".")
	}
	if j.Spec.EmergencyPoolGUID!="" {
        // Keep emergency live-tree snapshots separate from ordinary snapshot grouping.
        // No pre-scan and exactly one concurrent file read; never enter .zfs or another dataset.
        digest:=sha256.Sum256([]byte(j.Spec.Source+"|"+j.Spec.EmergencyPoolGUID))
        host:="terabeckup-emergency-"+hex.EncodeToString(digest[:16])
        args=args[:len(args)-8]
        args=append(args,"backup","--json","--host",host,"--group-by","host","--tag",fmt.Sprintf("job-%d",j.ID),"--tag","emergency-live","--tag","dataset-"+hex.EncodeToString(digest[:16]),"--no-scan","--read-concurrency","1","--one-file-system","--exclude",".zfs","--",".")
    }
    if j.Spec.Kind==store.Restore{
        if err:=os.Mkdir(j.Spec.Target,0700);err!=nil{return err}
	}
	if output==nil{output=io.Discard}
	cmd:=exec.Command(m.restic,args...)
	if snapshotPath!=""{cmd.Dir=snapshotPath}
	if j.Spec.EmergencyPoolGUID!=""{cmd.Dir=j.Spec.Source}
	cmd.Env=[]string{"PATH=/usr/local/bin:/usr/bin:/bin","LANG=C.UTF-8","HOME="+filepath.Dir(m.config.PasswordFile)}
	if m.remote{cmd.Env=append(cmd.Env,"RCLONE_CONFIG="+m.config.RcloneConfig)}
	cmd.Stdout=output
	cmd.Stderr=output
	if j.Spec.Kind==store.Catalog{cmd.Stderr=io.Discard}
	cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
	cmd.WaitDelay=5*time.Second
	if err:=ctx.Err();err!=nil{return err}
	if err:=cmd.Start();err!=nil{return err}
	done:=make(chan error,1)
	go func(){done<-cmd.Wait()}()
	select{
	case err:=<-done:
		if ctx.Err()!=nil{return ctx.Err()}
		if j.Spec.EmergencyPoolGUID!="" {
            var exit *exec.ExitError
            if errors.As(err,&exit)&&exit.ExitCode()==3{return emergencyPartialError{}}
        }
        return err
    case <-ctx.Done():
		_ = cmd.Process.Signal(os.Interrupt)
		timer:=time.NewTimer(m.grace)
		defer timer.Stop()
		select{
		case <-done:
			// Do not signal a reaped PID/group; external ownership is checked during recovery.
		case <-timer.C:
			_ = syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL)
			<-done
		}
		return ctx.Err()
	}
}

type Info struct{
	RestoreOnly bool `json:"restore_only,omitempty"`
	ID string `json:"id"`
	Backend string `json:"backend"`
	SourceRoots []string `json:"source_roots"`
	RestoreRoot string `json:"restore_root"`
}
func(m *Manager)Info()Info{
	backend:="local";if m.remote{backend="terabox"}
	return Info{ID:m.config.ID,Backend:backend,RestoreOnly:m.config.RestoreOnly,SourceRoots:append([]string{},m.config.SourceRoots...),RestoreRoot:m.config.RestoreRoot}
}
func(m *Manager)ValidateSpec(spec store.Spec)error{
	_,err:=m.arguments(store.Job{ID:1,State:store.Running,Spec:spec})
	return err
}
func(m *Manager)Binding()store.Binding{return BindingForConfig(m.config)}

func BindingForConfig(config Config)store.Binding{
	// Hash only trusted configuration paths, never secret contents.
	raw,_:=json.Marshal([]string{config.Location,config.PasswordFile,config.RcloneConfig})
	fp:=sha256.Sum256(raw);loc:=sha256.Sum256([]byte(config.Location))
	return store.Binding{ID:config.ID,Fingerprint:hex.EncodeToString(fp[:]),LocationHash:hex.EncodeToString(loc[:])}
}
