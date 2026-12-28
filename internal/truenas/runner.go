package truenas

import(
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type snapshotAPI interface{
	Datasets(context.Context)([]Dataset,error)
	Health(context.Context,string)(Health,error)
	createSnapshot(context.Context,string,string)(Snapshot,error)
	findSnapshot(context.Context,string,string)(Snapshot,bool,error)
	deleteCreated(context.Context,Snapshot)error
}
type backupRunner interface{
	Run(context.Context,store.Job,io.Writer)error
	RunSnapshot(context.Context,store.Job,string,io.Writer)error
}
type jobError string
func(e jobError)Error()string{return string(e)}
func(e jobError)JobResultCode()string{return string(e)}

type Runner struct{
	api snapshotAPI
	base backupRunner
	journal *Journal
	selection Selection
	repository string
	verify func(string,string)error
	poll time.Duration
	emergency *EmergencyRunner
}

func NewRunner(client *Client,base backupRunner,journal *Journal,repository string,selection Selection)(*Runner,error){
	if client==nil||base==nil||journal==nil||!repoID.MatchString(repository)||selection.Validate()!=nil{return nil,errors.New("invalid snapshot runner configuration")}
	return &Runner{api:client,base:base,journal:journal,repository:repository,selection:selection,verify:verifyLocalMount,poll:15*time.Second},nil
}

func(r *Runner)health(ctx context.Context,pool string)error{
	h,err:=r.api.Health(ctx,pool)
	if err!=nil||!h.Allowed||h.GUID!=r.selection.PoolGUID{return jobError("truenas_pool_unsafe")}
	return nil
}

func(r *Runner)Run(ctx context.Context,j store.Job,output io.Writer)error{
	if j.Spec.Repository!=r.repository{return jobError("truenas_selection_invalid")}
	// Never allow recovery to clear a repository block while an uncertain ZFS
	// mutation is still recorded. Reconcile offline first.
	if _,pending,err:=r.journal.Pending(r.repository);err!=nil||pending{return jobError("truenas_snapshot_pending")}
	if j.Spec.EmergencyPoolGUID!=""{if r.emergency==nil{return jobError("emergency_disabled")};return r.emergency.Run(ctx,j,output)}
	if j.Spec.Kind!=store.Backup{return r.base.Run(ctx,j,output)}
	if j.Spec.Source!=r.selection.Source{return jobError("truenas_selection_invalid")}
	if err:=ctx.Err();err!=nil{return err}
	list,err:=r.api.Datasets(ctx);if err!=nil{return jobError("truenas_inventory_unavailable")}
	dataset,err:=Select(list,r.selection);if err!=nil{return jobError("truenas_selection_invalid")}
	if err:=r.health(ctx,dataset.Pool);err!=nil{return err}
	if err:=r.verify(r.selection.Source,dataset.ID);err!=nil{return jobError("truenas_mount_unverified")}
	name,err:=newSnapshotName(j.ID);if err!=nil{return err}
	intent:=Intent{Repository:r.repository,JobID:j.ID,Dataset:dataset.ID,Name:name}
	if err:=r.journal.Begin(intent);err!=nil{return jobError("truenas_journal_failed")}
	created,err:=r.api.createSnapshot(ctx,dataset.ID,name)
	if err!=nil{return jobError("truenas_snapshot_create_uncertain")}
	if !validSnapshot(created,dataset.ID,name){return jobError("truenas_snapshot_create_uncertain")}
	path:=filepath.Join(r.selection.Source,".zfs","snapshot",name)
	if err:=r.verify(path,created.ID);err!=nil{return jobError("truenas_snapshot_mount_unverified")}
	if err:=r.health(ctx,dataset.Pool);err!=nil{return err}

	runCtx,cancelRun:=context.WithCancel(ctx);defer cancelRun()
	monitorCtx,stopMonitor:=context.WithCancel(ctx);defer stopMonitor()
	monitorDone:=make(chan error,1)
	go func(){
		ticker:=time.NewTicker(r.poll);defer ticker.Stop()
		for{
			select{
			case <-monitorCtx.Done():monitorDone<-nil;return
			case <-ticker.C:
				err:=r.health(monitorCtx,dataset.Pool)
				if monitorCtx.Err()!=nil{monitorDone<-nil;return}
				if err!=nil{cancelRun();monitorDone<-err;return}
			}
		}
	}()
	summary:=&summaryDetector{}
	if output==nil{output=io.Discard}
	runErr:=r.base.RunSnapshot(runCtx,j,path,io.MultiWriter(output,summary))
	stopMonitor()
	if err:=<-monitorDone;err!=nil{return err}
	if runErr!=nil{return runErr}
	if err:=ctx.Err();err!=nil{return err}
	if !store.ValidSnapshot(summary.id){return jobError("truenas_backup_unconfirmed")}
	if err:=r.health(ctx,dataset.Pool);err!=nil{return err}
	if err:=r.api.deleteCreated(ctx,created);err!=nil{return jobError("truenas_snapshot_cleanup_uncertain")}
	if err:=r.journal.clear(intent);err!=nil{return jobError("truenas_journal_failed")}
	return nil
}

// ReconcileAbsent performs no deletion. The operator must first stop all
// engine and external operations and inspect/remove the exact owned snapshot
// in the NAS UI if appropriate. Only a verified absence clears the journal.
func(r *Runner)ReconcileAbsent(ctx context.Context,confirmed bool)error{
	if !confirmed{return errors.New("exclusive access confirmation required")}
	i,ok,err:=r.journal.Pending(r.repository)
	if err!=nil{return err};if !ok{return errors.New("no pending snapshot")}
	if i.Dataset!=r.selection.Dataset{return ErrPending}
	if err:=r.health(ctx,strings.SplitN(i.Dataset,"/",2)[0]);err!=nil{return err}
	_,found,err:=r.api.findSnapshot(ctx,i.Dataset,i.Name)
	if err!=nil||found{return ErrPending}
	return r.journal.clear(i)
}

// Parse only bounded JSON lines; a successful process exit alone is not
// sufficient to remove a source snapshot.
type summaryDetector struct{
	line []byte
	drop bool
	id string
}
func(s *summaryDetector)Write(b []byte)(int,error){
	n:=len(b)
	const limit=64*1024
	for len(b)>0{
		i:=bytes.IndexByte(b,'\n')
		if i<0{
			if !s.drop&&len(s.line)+len(b)<=limit{s.line=append(s.line,b...)}else{s.line=nil;s.drop=true}
			break
		}
		if !s.drop&&len(s.line)+i<=limit{
			s.line=append(s.line,b[:i]...)
			var v struct{Type string `json:"message_type"`;ID string `json:"snapshot_id"`}
			if json.Unmarshal(s.line,&v)==nil&&v.Type=="summary"&&store.ValidSnapshot(v.ID){s.id=v.ID}
		}
		s.line=s.line[:0];s.drop=false;b=b[i+1:]
	}
	return n,nil
}
