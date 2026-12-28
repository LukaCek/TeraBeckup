// Package store owns durable job metadata. It never stores credentials or executes commands.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type State string

const (
	Queued State = "queued"
	Running State = "running"
	Succeeded State = "succeeded"
	Failed State = "failed"
	Canceled State = "canceled"
	Interrupted State = "interrupted"
)

type Kind string

const (
	Backup Kind = "backup"
	Check Kind = "check"
	Restore Kind = "restore"
	Prune Kind = "prune"
	Init Kind = "init"
	Catalog Kind = "catalog"
)

var ErrTransition = errors.New("job missing or invalid state transition")
var ErrInvalid = errors.New("invalid job specification")
var keyPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$")
var snapshotPattern = regexp.MustCompile("^[0-9a-f]{64}$")
var poolGUIDPattern = regexp.MustCompile("^[0-9]{1,20}$")

type Spec struct {
	Repository string `json:"repository"`
	Kind Kind `json:"kind"`
	Source string `json:"source,omitempty"`
	Target string `json:"target,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	EmergencyPoolGUID string `json:"emergency_pool_guid,omitempty"`
}

func (s Spec) Validate() error {
	if !keyPattern.MatchString(s.Repository) { return ErrInvalid }
	if s.EmergencyPoolGUID!="" && (s.Kind!=Backup || !poolGUIDPattern.MatchString(s.EmergencyPoolGUID) || s.EmergencyPoolGUID=="0" || !strings.HasPrefix(s.Source,"/mnt/")) { return ErrInvalid }
	switch s.Kind {
	case Backup:
		if !filepath.IsAbs(s.Source) || filepath.Clean(s.Source) != s.Source || s.Source == "/" || s.Target != "" || s.Snapshot != "" { return ErrInvalid }
	case Restore:
		if !filepath.IsAbs(s.Target) || filepath.Clean(s.Target) != s.Target || s.Target == "/" || s.Source != "" || !snapshotPattern.MatchString(s.Snapshot) { return ErrInvalid }
	case Check, Prune, Init, Catalog:
		if s.Source != "" || s.Target != "" || s.Snapshot != "" { return ErrInvalid }
	default:
		return ErrInvalid
	}
	return nil
}

type Job struct {
	ID int64 `json:"id"`
	Spec Spec `json:"spec"`
	State State `json:"state"`
	CreatedAt int64 `json:"created_at_ms"`
	StartedAt *int64 `json:"started_at_ms,omitempty"`
	FinishedAt *int64 `json:"finished_at_ms,omitempty"`
	ResultCode string `json:"result_code,omitempty"`
	ScheduleID string `json:"schedule_id,omitempty"`
	Progress Progress `json:"progress"`
	CancelRequested bool `json:"cancel_requested"`
	RecoveryCheck bool `json:"recovery_check"`
	OutputSnapshot string `json:"snapshot_id,omitempty"`
	PartialSnapshot string `json:"partial_snapshot_id,omitempty"`
	ReadErrors int64 `json:"read_errors,omitempty"`
	ReadErrorExamples []string `json:"read_error_examples,omitempty"`
}

type Store struct { db *sql.DB; dir string }

const schema = `
CREATE TABLE jobs (
 id INTEGER PRIMARY KEY,
 repository TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('backup','check','restore','prune','init')),
 source TEXT NOT NULL DEFAULT '',
 target TEXT NOT NULL DEFAULT '',
 snapshot TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('queued','running','succeeded','failed','canceled','interrupted')),
 created_at INTEGER NOT NULL,
 started_at INTEGER,
 finished_at INTEGER,
 result_code TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX one_active_job ON jobs(state) WHERE state='running';
CREATE INDEX queued_jobs ON jobs(state,id);
PRAGMA user_version=1;
`

// Open requires a dedicated private state directory on a local filesystem.
// The database contains paths and operational metadata, not passwords.
func Open(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil { return nil, err }
	if err := os.MkdirAll(abs, 0700); err != nil { return nil, err }
	info, err := os.Lstat(abs)
	if err != nil { return nil, err }
	if !info.IsDir() || info.Mode().Perm() & 0077 != 0 { return nil, errors.New("state directory must be private (0700)") }
	path := filepath.Join(abs, "engine.sqlite")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err == nil {
		if err = f.Close(); err != nil { return nil, err }
	} else if !errors.Is(err, os.ErrExist) { return nil, err }
	info, err = os.Lstat(path)
	if err != nil { return nil, err }
	if !info.Mode().IsRegular() || info.Mode().Perm() & 0077 != 0 { return nil, errors.New("database must be a private regular file") }
	u := url.URL{Scheme:"file", Path:path}
	u.RawQuery = "_busy_timeout=5000&_journal_mode=WAL&_synchronous=FULL&_foreign_keys=on&_txlock=immediate"
	db, err := sql.Open("sqlite3", u.String())
	if err != nil { return nil, err }
	db.SetMaxOpenConns(1)
	s := &Store{db:db,dir:abs}
	if err := s.migrate(); err != nil { db.Close(); return nil, err }
	return s,nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx,nil)
	if err != nil { return err }
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx,"PRAGMA user_version").Scan(&version); err != nil { return err }
	switch version {
	case 0:
		if _,err := tx.ExecContext(ctx,schema); err != nil { return err }
	fallthrough
	case 1:
		if _,err := tx.ExecContext(ctx,schema2); err != nil { return err }
	fallthrough
	case 2:
		if _,err := tx.ExecContext(ctx,schema3); err != nil { return err }
	fallthrough
	case 3:
		if _,err := tx.ExecContext(ctx,schema4); err != nil { return err }
	fallthrough
	case 4:
		if _,err := tx.ExecContext(ctx,schema5); err != nil { return err }
	fallthrough
	case 5:
		if _,err := tx.ExecContext(ctx,schema6); err != nil { return err }
	case 6:
	default: return fmt.Errorf("unsupported schema version %d",version)
	}
	return tx.Commit()
}

const columnsV5 = "id,repository,kind,source,target,snapshot,state,created_at,started_at,finished_at,result_code,schedule_id,progress_fraction,bytes_done,total_bytes,cancel_requested,recovery_check,output_snapshot"
const columns = columnsV5+",emergency_pool_guid,partial_snapshot,read_errors,read_error_examples"

type scanner interface { Scan(...any) error }

func scan(row scanner) (Job,error) {
	var j Job
	var examples string
	err := row.Scan(&j.ID,&j.Spec.Repository,&j.Spec.Kind,&j.Spec.Source,&j.Spec.Target,&j.Spec.Snapshot,&j.State,&j.CreatedAt,&j.StartedAt,&j.FinishedAt,&j.ResultCode,&j.ScheduleID,&j.Progress.Fraction,&j.Progress.BytesDone,&j.Progress.TotalBytes,&j.CancelRequested,&j.RecoveryCheck,&j.OutputSnapshot,&j.Spec.EmergencyPoolGUID,&j.PartialSnapshot,&j.ReadErrors,&examples)
	if err==nil{err=json.Unmarshal([]byte(examples),&j.ReadErrorExamples)}
	return j,err
}

func (s *Store) Enqueue(ctx context.Context, spec Spec) (Job,error) {
	if err := spec.Validate(); err != nil { return Job{},err }
	if spec.EmergencyPoolGUID!="" { return Job{},ErrInvalid }
	return scan(s.db.QueryRowContext(ctx,`INSERT INTO jobs(repository,kind,source,target,snapshot,state,created_at) VALUES(?,?,?,?,?,'queued',?) RETURNING `+columns,
		spec.Repository,spec.Kind,spec.Source,spec.Target,spec.Snapshot,time.Now().UTC().UnixMilli()))
}

func (s *Store) Get(ctx context.Context,id int64) (Job,error) {
	return scan(s.db.QueryRowContext(ctx,"SELECT "+columns+" FROM jobs WHERE id=?",id))
}

// Claim atomically claims the oldest queued job if no job is running.
// The partial unique index independently enforces the single-active-job invariant.
func (s *Store) Claim(ctx context.Context) (Job,bool,error) {
	j,err := scan(s.db.QueryRowContext(ctx,`UPDATE jobs SET state='running',started_at=? WHERE id=(SELECT q.id FROM jobs q WHERE q.state='queued' AND q.emergency_pool_guid='' AND (q.recovery_check=1 OR NOT EXISTS(SELECT 1 FROM repository_blocks b WHERE b.repository=q.repository)) ORDER BY q.id LIMIT 1) AND state='queued' AND NOT EXISTS(SELECT 1 FROM jobs WHERE state='running') RETURNING `+columns,time.Now().UTC().UnixMilli()))
	if errors.Is(err,sql.ErrNoRows) { return Job{},false,nil }
	return j,err==nil,err
}

// Finish only accepts terminal outcomes and cannot overwrite a previous result.
func (s *Store) Finish(ctx context.Context,id int64,state State,code string) error {
	return s.FinishWithSnapshot(ctx,id,state,code,"")
}

func ValidSnapshot(id string)bool{return snapshotPattern.MatchString(id)}

func (s *Store) FinishWithSnapshot(ctx context.Context,id int64,state State,code,snapshot string) error {
	return s.finish(ctx,id,state,code,snapshot,nil,"",0,nil)
}

func (s *Store) finish(ctx context.Context,id int64,state State,code,snapshot string,catalog []SnapshotEntry,partial string,readErrors int64,examples []string) error {
	switch state { case Succeeded,Failed,Canceled,Interrupted: default: return ErrInvalid }
	if code != "" && !keyPattern.MatchString(code) { return ErrInvalid }
	tx,err:=s.db.BeginTx(ctx,nil)
	if err!=nil{return err}
	defer tx.Rollback()
	var repo string
	var kind Kind
	var recovery bool
	var emergencyGUID string
	err=tx.QueryRowContext(ctx,"SELECT repository,kind,recovery_check,emergency_pool_guid FROM jobs WHERE id=? AND state='running'",id).Scan(&repo,&kind,&recovery,&emergencyGUID)
	if errors.Is(err,sql.ErrNoRows){return ErrTransition}
	if err!=nil{return err}
	if snapshot!=""&&(!ValidSnapshot(snapshot)||state!=Succeeded||kind!=Backup){return ErrInvalid}
	if len(examples)>50||(len(examples)>0&&emergencyGUID==""){return ErrInvalid}
	for _,v:=range examples{if !validEmergencyExample(v){return ErrInvalid}}
	if examples==nil{examples=[]string{}}
	encoded,err:=json.Marshal(examples);if err!=nil{return err}
	if readErrors<0 || (readErrors>0 && emergencyGUID=="") || (partial!="" && (!ValidSnapshot(partial)||emergencyGUID==""||state!=Failed||code!="emergency_partial_snapshot"||snapshot!="")) {return ErrInvalid}
	if catalog!=nil&&(kind!=Catalog||state!=Succeeded){return ErrInvalid}
	if kind==Catalog&&state==Succeeded&&catalog==nil{return ErrInvalid}
	now:=time.Now().UTC().UnixMilli()
	if catalog!=nil{
		if err:=saveCatalog(ctx,tx,repo,id,now,catalog);err!=nil{return err}
	}
	if err:=changed(tx.ExecContext(ctx,"UPDATE jobs SET state=?,finished_at=?,result_code=?,output_snapshot=?,partial_snapshot=?,read_errors=?,read_error_examples=?,progress_fraction=CASE WHEN ?='succeeded' AND kind='backup' THEN 1 ELSE progress_fraction END WHERE id=? AND state='running'",state,now,code,snapshot,partial,readErrors,string(encoded),state,id));err!=nil{return err}
	if recovery&&state==Succeeded{
		if _,err:=tx.ExecContext(ctx,"DELETE FROM repository_blocks WHERE repository=?",repo);err!=nil{return err}
	}else if state!=Succeeded&&(code!="unknown_repository"||recovery)&&!(emergencyGUID!=""&&strings.HasPrefix(code,"emergency_preflight_")){
		if _,err:=tx.ExecContext(ctx,`INSERT INTO repository_blocks(repository,job_id,reason,since_ms) VALUES(?,?,?,?)
ON CONFLICT(repository) DO UPDATE SET job_id=excluded.job_id,reason=excluded.reason,since_ms=excluded.since_ms`,repo,id,code,now);err!=nil{return err}
	}
	return tx.Commit()
}

func (s *Store) CancelQueued(ctx context.Context,id int64) error {
	return changed(s.db.ExecContext(ctx,"UPDATE jobs SET state='canceled',finished_at=?,result_code='canceled_before_start' WHERE id=? AND state='queued'",time.Now().UTC().UnixMilli(),id))
}

func changed(result sql.Result,err error) error {
	if err != nil { return err }
	n,err := result.RowsAffected()
	if err != nil { return err }
	if n != 1 { return ErrTransition }
	return nil
}

func (s *Store) List(ctx context.Context,limit int) ([]Job,error) {
	if limit < 1 || limit > 1000 { return nil,ErrInvalid }
	rows,err := s.db.QueryContext(ctx,"SELECT "+columns+" FROM jobs ORDER BY id DESC LIMIT ?",limit)
	if err != nil { return nil,err }
	defer rows.Close()
	jobs := make([]Job,0)
	for rows.Next() {
		j,err := scan(rows); if err != nil { return nil,err }
		jobs=append(jobs,j)
	}
	return jobs,rows.Err()
}
