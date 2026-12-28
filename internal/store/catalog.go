package store

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "time"
)

// Rebuild the jobs table to extend its kind constraint, preserving all v4
// fields and foreign keys. All statements run in the existing migration tx.
const schema5 = `
ALTER TABLE repository_blocks RENAME TO repository_blocks_v4;
ALTER TABLE jobs RENAME TO jobs_v4;
CREATE TABLE jobs (
 id INTEGER PRIMARY KEY,
 repository TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('backup','check','restore','prune','init','catalog')),
 source TEXT NOT NULL DEFAULT '',
 target TEXT NOT NULL DEFAULT '',
 snapshot TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('queued','running','succeeded','failed','canceled','interrupted')),
 created_at INTEGER NOT NULL,
 started_at INTEGER,
 finished_at INTEGER,
 result_code TEXT NOT NULL DEFAULT '',
 schedule_id TEXT NOT NULL DEFAULT '',
 progress_fraction REAL NOT NULL DEFAULT 0,
 bytes_done INTEGER NOT NULL DEFAULT 0,
 total_bytes INTEGER NOT NULL DEFAULT 0,
 cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK(cancel_requested IN (0,1)),
 recovery_check INTEGER NOT NULL DEFAULT 0 CHECK(recovery_check IN (0,1)),
 output_snapshot TEXT NOT NULL DEFAULT ''
);
INSERT INTO jobs (`+columnsV5+`) SELECT `+columnsV5+` FROM jobs_v4;
CREATE TABLE repository_blocks (
 repository TEXT PRIMARY KEY,
 job_id INTEGER NOT NULL REFERENCES jobs(id),
 reason TEXT NOT NULL,
 since_ms INTEGER NOT NULL
);
INSERT INTO repository_blocks SELECT repository,job_id,reason,since_ms FROM repository_blocks_v4;
DROP TABLE repository_blocks_v4;
DROP TABLE jobs_v4;
CREATE UNIQUE INDEX one_active_job ON jobs(state) WHERE state='running';
CREATE INDEX queued_jobs ON jobs(state,id);
CREATE UNIQUE INDEX one_active_per_schedule ON jobs(schedule_id) WHERE schedule_id<>'' AND state IN ('queued','running');
CREATE UNIQUE INDEX one_recovery_per_repository ON jobs(repository) WHERE recovery_check=1 AND state IN ('queued','running');
CREATE TABLE snapshot_catalogs (
 repository TEXT PRIMARY KEY,
 job_id INTEGER NOT NULL REFERENCES jobs(id),
 captured_at_ms INTEGER NOT NULL,
 entries_json TEXT NOT NULL
);
PRAGMA user_version=5;
`

const MaxCatalogEntries=10000

type SnapshotEntry struct{
 ID string `json:"id"`
 Time time.Time `json:"time"`
}
type SnapshotCatalog struct{
 Repository string `json:"repository"`
 JobID int64 `json:"job_id"`
 CapturedAtMS int64 `json:"captured_at_ms"`
 Entries []SnapshotEntry `json:"entries"`
}
func validCatalog(entries []SnapshotEntry)bool{
 if entries==nil||len(entries)>MaxCatalogEntries{return false}
 seen:=make(map[string]bool,len(entries))
 for _,e:=range entries{
  if !ValidSnapshot(e.ID)||seen[e.ID]||e.Time.IsZero()||e.Time.Year()<1||e.Time.Year()>9999{return false}
  seen[e.ID]=true
 }
 return true
}
func saveCatalog(ctx context.Context,tx *sql.Tx,repo string,id,now int64,entries []SnapshotEntry)error{
 if !validCatalog(entries){return ErrInvalid}
 b,err:=json.Marshal(entries);if err!=nil{return err}
 _,err=tx.ExecContext(ctx,`INSERT INTO snapshot_catalogs(repository,job_id,captured_at_ms,entries_json) VALUES(?,?,?,?)
 ON CONFLICT(repository) DO UPDATE SET job_id=excluded.job_id,captured_at_ms=excluded.captured_at_ms,entries_json=excluded.entries_json`,repo,id,now,string(b))
 return err
}
func(s *Store)FinishWithCatalog(ctx context.Context,id int64,entries []SnapshotEntry)error{
 if !validCatalog(entries){return ErrInvalid}
 return s.finish(ctx,id,Succeeded,"ok","",entries,"",0,nil)
}
func(s *Store)SnapshotCatalog(ctx context.Context,repo string)(SnapshotCatalog,error){
 v:=SnapshotCatalog{Repository:repo,Entries:[]SnapshotEntry{}}
 if !keyPattern.MatchString(repo){return v,ErrInvalid}
 var raw string
 err:=s.db.QueryRowContext(ctx,"SELECT job_id,captured_at_ms,entries_json FROM snapshot_catalogs WHERE repository=?",repo).Scan(&v.JobID,&v.CapturedAtMS,&raw)
 if errors.Is(err,sql.ErrNoRows){return v,nil};if err!=nil{return v,err}
 if err:=json.Unmarshal([]byte(raw),&v.Entries);err!=nil||!validCatalog(v.Entries){return SnapshotCatalog{},ErrInvalid}
 return v,nil
}
