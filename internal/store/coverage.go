package store

import (
	"context"
	"database/sql"
	"errors"
)

// BackupHistory returns the latest attempt and latest recorded success with a
// full snapshot ID, for this exact repository and source (not global history).
// Reading this history does not verify that the snapshot still exists.
func (s *Store) BackupHistory(ctx context.Context, repository, source string) (last, success *Job, err error) {
	spec := Spec{Repository: repository, Source: source, Kind: Backup}
	if err = spec.Validate(); err != nil {
		return
	}
	const scope = " FROM jobs WHERE repository=? AND source=? AND kind='backup' AND emergency_pool_guid=''"
	last, err = s.coverageJob(ctx, "SELECT "+columns+scope+" ORDER BY id DESC LIMIT 1", repository, source)
	if err != nil || last == nil {
		return
	}
	if last.State == Succeeded && ValidSnapshot(last.OutputSnapshot) {
		return last, last, nil
	}
	success, err = s.coverageJob(ctx, "SELECT "+columns+scope+" AND state='succeeded' AND length(output_snapshot)=64 AND id<=? ORDER BY id DESC LIMIT 1", repository, source, last.ID)
	if success != nil && !ValidSnapshot(success.OutputSnapshot) {
		success = nil
	}
	return
}

func (s *Store) coverageJob(ctx context.Context, query string, args ...any) (*Job, error) {
	j, err := scan(s.db.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// RestoreVerified identifies full restores validated by Restic --verify.
// Successful historical restores without this result do not count as evidence.
const RestoreVerified = "restore_verified"

func (s *Store) VerifiedRestore(ctx context.Context, repository, snapshot string, afterID int64) (*Job, error) {
	if !keyPattern.MatchString(repository) || !ValidSnapshot(snapshot) || afterID <= 0 {
		return nil, ErrInvalid
	}
	return s.coverageJob(ctx, "SELECT "+columns+" FROM jobs WHERE repository=? AND snapshot=? AND id>? AND kind='restore' AND state='succeeded' AND result_code=? ORDER BY id DESC LIMIT 1", repository, snapshot, afterID, RestoreVerified)
}
