package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A rescue is a separately authorized backup of an exact dataset identity.
// Its state is additive so existing history and successful snapshot semantics survive.
const schema6 = `
ALTER TABLE jobs ADD COLUMN emergency_pool_guid TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN partial_snapshot TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs ADD COLUMN read_errors INTEGER NOT NULL DEFAULT 0 CHECK(read_errors>=0);
ALTER TABLE jobs ADD COLUMN read_error_examples TEXT NOT NULL DEFAULT '[]';
PRAGMA user_version=6;
`

// EnqueueEmergencyBatch accepts one ordered, explicit batch. A busy engine,
// unfinished rescue or blocked destination prevents a new batch. All or none.
func (s *Store) EnqueueEmergencyBatch(ctx context.Context, specs []Spec) ([]Job, error) {
	if len(specs) == 0 || len(specs) > 32 {
		return nil, ErrInvalid
	}
	seen := map[string]bool{}
	for _, v := range specs {
		if v.Validate() != nil || v.EmergencyPoolGUID == "" || seen[v.Source] {
			return nil, ErrInvalid
		}
		seen[v.Source] = true
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var busy int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE state='running' OR (state='queued' AND emergency_pool_guid<>'')`).Scan(&busy); err != nil {
		return nil, err
	}
	if busy > 0 {
		return nil, ErrTransition
	}
	for _, v := range specs {
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM repository_blocks WHERE repository=?", v.Repository).Scan(&busy); err != nil {
			return nil, err
		}
		if busy > 0 {
			return nil, ErrTransition
		}
	}
	jobs := make([]Job, 0, len(specs))
	for _, v := range specs {
		j, err := scan(tx.QueryRowContext(ctx, `INSERT INTO jobs(repository,kind,source,state,created_at,emergency_pool_guid) VALUES(?,'backup',?,'queued',?,?) RETURNING `+columns, v.Repository, v.Source, time.Now().UTC().UnixMilli(), v.EmergencyPoolGUID))
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return jobs, nil
}

// ClaimEmergency does not take ordinary backups or prune operations. A prior
// uncertain rescue blocks the destination until explicitly checked. Recovery,
// restore and catalog jobs may run on the destination without reading source.
func (s *Store) ClaimEmergency(ctx context.Context) (Job, bool, error) {
	j, err := scan(s.db.QueryRowContext(ctx, `UPDATE jobs SET state='running',started_at=? WHERE id=(SELECT q.id FROM jobs q
 WHERE q.state='queued' AND (q.emergency_pool_guid<>'' OR q.kind IN ('check','restore','catalog','init'))
 AND (q.recovery_check=1 OR NOT EXISTS(SELECT 1 FROM repository_blocks b WHERE b.repository=q.repository))
 ORDER BY CASE WHEN q.recovery_check=1 THEN 0 WHEN q.emergency_pool_guid<>'' THEN 1 ELSE 2 END,q.id LIMIT 1)
 AND state='queued' AND NOT EXISTS(SELECT 1 FROM jobs WHERE state='running') RETURNING `+columns, time.Now().UTC().UnixMilli()))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	return j, err == nil, err
}

func (s *Store) FinishEmergency(ctx context.Context, id int64, state State, code, snapshot, partial string, readErrors int64, examples ...string) error {
	return s.finish(ctx, id, state, code, snapshot, nil, partial, readErrors, examples)
}

func validEmergencyExample(p string) bool {
	if p == "" || len(p) > 512 || !utf8.ValidString(p) || filepath.IsAbs(p) || filepath.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
