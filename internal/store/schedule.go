package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

const schema2 = `
ALTER TABLE jobs ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN progress_fraction REAL NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN bytes_done INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN total_bytes INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX one_active_per_schedule ON jobs(schedule_id) WHERE schedule_id<>'' AND state IN ('queued','running');
CREATE TABLE schedules (
 id TEXT PRIMARY KEY,
 repository TEXT NOT NULL,
 source TEXT NOT NULL,
 interval_ms INTEGER NOT NULL CHECK(interval_ms BETWEEN 60000 AND 31536000000),
 next_due_ms INTEGER NOT NULL,
 enabled INTEGER NOT NULL CHECK(enabled IN (0,1))
);
CREATE INDEX due_schedules ON schedules(enabled,next_due_ms);
PRAGMA user_version=2;
`

type Schedule struct {
	ID string `json:"id"`
	Repository string `json:"repository"`
	Source string `json:"source"`
	IntervalMS int64 `json:"interval_ms"`
	NextDueMS int64 `json:"next_due_ms"`
	Enabled bool `json:"enabled"`
}

func (s Schedule) Spec() Spec {
	return Spec{Repository:s.Repository,Kind:Backup,Source:s.Source}
}

func (s Schedule) Validate() error {
	if !keyPattern.MatchString(s.ID)||s.IntervalMS<60000||s.IntervalMS>31536000000||s.NextDueMS<=0||s.NextDueMS>253402300799999{return ErrInvalid}
	return s.Spec().Validate()
}

// PutSchedule is an explicit user/admin update. A restart does not reset due times.
// Disabling a schedule prevents future jobs; it does not cancel already queued jobs.
func (s *Store) PutSchedule(ctx context.Context,v Schedule) error {
	if err:=v.Validate();err!=nil{return err}
	_,err:=s.db.ExecContext(ctx,`INSERT INTO schedules(id,repository,source,interval_ms,next_due_ms,enabled) VALUES(?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET repository=excluded.repository,source=excluded.source,interval_ms=excluded.interval_ms,next_due_ms=excluded.next_due_ms,enabled=excluded.enabled`,v.ID,v.Repository,v.Source,v.IntervalMS,v.NextDueMS,v.Enabled)
	return err
}

func scanSchedule(row scanner)(Schedule,error){
	var v Schedule
	err:=row.Scan(&v.ID,&v.Repository,&v.Source,&v.IntervalMS,&v.NextDueMS,&v.Enabled)
	return v,err
}

func (s *Store) Schedules(ctx context.Context)([]Schedule,error){
	rows,err:=s.db.QueryContext(ctx,"SELECT id,repository,source,interval_ms,next_due_ms,enabled FROM schedules ORDER BY id")
	if err!=nil{return nil,err}
	defer rows.Close()
	out:=make([]Schedule,0)
	for rows.Next(){v,err:=scanSchedule(rows);if err!=nil{return nil,err};out=append(out,v)}
	return out,rows.Err()
}

// EnqueueDue advances each due schedule and enqueues at most one outstanding
// job per schedule in the same transaction. Missed intervals are coalesced;
// the next due time stays aligned to the original UTC interval.
func (s *Store) EnqueueDue(ctx context.Context,now time.Time)(int,error){
	ms:=now.UTC().UnixMilli()
	if ms<=0||ms>253402300799999{return 0,ErrInvalid}
	tx,err:=s.db.BeginTx(ctx,nil)
	if err!=nil{return 0,err}
	defer tx.Rollback()
	rows,err:=tx.QueryContext(ctx,"SELECT id,repository,source,interval_ms,next_due_ms,enabled FROM schedules WHERE enabled=1 AND next_due_ms<=? ORDER BY next_due_ms,id LIMIT 1000",ms)
	if err!=nil{return 0,err}
	var due []Schedule
	for rows.Next(){v,err:=scanSchedule(rows);if err!=nil{rows.Close();return 0,err};due=append(due,v)}
	err=rows.Err();rows.Close();if err!=nil{return 0,err}
	count:=0
	for _,v:=range due{
		if err:=v.Validate();err!=nil{return 0,err}
		next:=ms+v.IntervalMS-(ms-v.NextDueMS)%v.IntervalMS
		if _,err:=tx.ExecContext(ctx,"UPDATE schedules SET next_due_ms=? WHERE id=?",next,v.ID);err!=nil{return 0,err}
		result,err:=tx.ExecContext(ctx,`INSERT INTO jobs(repository,kind,source,state,created_at,schedule_id)
SELECT ?,'backup',?,'queued',?,? WHERE NOT EXISTS (SELECT 1 FROM jobs WHERE schedule_id=? AND state IN ('queued','running'))`,v.Repository,v.Source,ms,v.ID,v.ID)
		if err!=nil{return 0,err}
		n,err:=result.RowsAffected();if err!=nil{return 0,err};count+=int(n)
	}
	if err:=tx.Commit();err!=nil{return 0,err}
	return count,nil
}

type Progress struct{
	Fraction float64 `json:"fraction"`
	BytesDone int64 `json:"bytes_done"`
	TotalBytes int64 `json:"total_bytes"`
}

func (s *Store) UpdateProgress(ctx context.Context,id int64,p Progress)error{
	if math.IsNaN(p.Fraction)||math.IsInf(p.Fraction,0)||p.Fraction<0||p.Fraction>1||p.BytesDone<0||p.TotalBytes<0{return ErrInvalid}
	return changed(s.db.ExecContext(ctx,"UPDATE jobs SET progress_fraction=?,bytes_done=?,total_bytes=? WHERE id=? AND state='running'",p.Fraction,p.BytesDone,p.TotalBytes,id))
}

func (s *Store) Active(ctx context.Context)(Job,bool,error){
	j,err:=scan(s.db.QueryRowContext(ctx,"SELECT "+columns+" FROM jobs WHERE state='running'"))
	if errors.Is(err,sql.ErrNoRows){return Job{},false,nil}
	return j,err==nil,err
}
