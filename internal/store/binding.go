package store

import (
	"context"
	"errors"
)

const schema4 = `
ALTER TABLE jobs ADD COLUMN output_snapshot TEXT NOT NULL DEFAULT '';
CREATE TABLE repository_bindings (
 id TEXT PRIMARY KEY,
 fingerprint TEXT NOT NULL,
 location_hash TEXT NOT NULL UNIQUE
);
PRAGMA user_version=4;
`

var ErrRepositoryChanged=errors.New("repository identity changed or location is already bound")

type Binding struct{ID,Fingerprint,LocationHash string}

// BindRepositories refuses reuse of a logical ID for a different configured
// location or credential-file path, and aliases of an already bound location.
// The remote account itself is not attested by these local hashes.
func(s *Store)BindRepositories(ctx context.Context,bindings []Binding)error{
	tx,err:=s.db.BeginTx(ctx,nil);if err!=nil{return err};defer tx.Rollback()
	for _,b:=range bindings{
		if !keyPattern.MatchString(b.ID)||!ValidSnapshot(b.Fingerprint)||!ValidSnapshot(b.LocationHash){return ErrInvalid}
		if _,err:=tx.ExecContext(ctx,"INSERT INTO repository_bindings(id,fingerprint,location_hash) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING",b.ID,b.Fingerprint,b.LocationHash);err!=nil{return ErrRepositoryChanged}
		var fp,loc string
		if err:=tx.QueryRowContext(ctx,"SELECT fingerprint,location_hash FROM repository_bindings WHERE id=?",b.ID).Scan(&fp,&loc);err!=nil{return err}
		if fp!=b.Fingerprint||loc!=b.LocationHash{return ErrRepositoryChanged}
	}
	return tx.Commit()
}
