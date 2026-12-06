package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const schema3 = `
ALTER TABLE jobs ADD COLUMN cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK(cancel_requested IN (0,1));
ALTER TABLE jobs ADD COLUMN recovery_check INTEGER NOT NULL DEFAULT 0 CHECK(recovery_check IN (0,1));
CREATE TABLE repository_blocks (
 repository TEXT PRIMARY KEY,
 job_id INTEGER NOT NULL REFERENCES jobs(id),
 reason TEXT NOT NULL,
 since_ms INTEGER NOT NULL
);
CREATE UNIQUE INDEX one_recovery_per_repository ON jobs(repository) WHERE recovery_check=1 AND state IN ('queued','running');
PRAGMA user_version=3;
`

type Block struct{
	Repository string `json:"repository"`
	JobID int64 `json:"job_id"`
	Reason string `json:"reason"`
	SinceMS int64 `json:"since_ms"`
}

func(s *Store)Blocks(ctx context.Context)([]Block,error){
	rows,err:=s.db.QueryContext(ctx,"SELECT repository,job_id,reason,since_ms FROM repository_blocks ORDER BY repository")
	if err!=nil{return nil,err}
	defer rows.Close()
	out:=make([]Block,0)
	for rows.Next(){var b Block;if err:=rows.Scan(&b.Repository,&b.JobID,&b.Reason,&b.SinceMS);err!=nil{return nil,err};out=append(out,b)}
	return out,rows.Err()
}

func(s *Store)RequestCancel(ctx context.Context,id int64)error{
	return changed(s.db.ExecContext(ctx,`UPDATE jobs SET cancel_requested=1,
state=CASE WHEN state='queued' THEN 'canceled' ELSE state END,
finished_at=CASE WHEN state='queued' THEN ? ELSE finished_at END,
result_code=CASE WHEN state='queued' THEN 'canceled_before_start' ELSE result_code END
WHERE id=? AND state IN ('queued','running')`,time.Now().UTC().UnixMilli(),id))
}

// EnqueueRecovery follows operator verification of exclusive repository access.
// A full data check must succeed before that repository is unblocked.
func(s *Store)EnqueueRecovery(ctx context.Context,repo string,confirmed bool)(Job,error){
	if !confirmed||!keyPattern.MatchString(repo){return Job{},ErrInvalid}
	j,err:=scan(s.db.QueryRowContext(ctx,`INSERT INTO jobs(repository,kind,state,created_at,recovery_check)
SELECT ?,'check','queued',?,1 WHERE EXISTS(SELECT 1 FROM repository_blocks WHERE repository=?)
AND NOT EXISTS(SELECT 1 FROM jobs WHERE repository=? AND recovery_check=1 AND state IN ('queued','running'))
RETURNING `+columns,repo,time.Now().UTC().UnixMilli(),repo,repo))
	if errors.Is(err,sql.ErrNoRows){return Job{},ErrTransition}
	return j,err
}
