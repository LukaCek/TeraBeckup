package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

func TestSnapshotEvidenceUsesExactSnapshotAndRecentObservations(t *testing.T) {
	ctx := context.Background()
	f := setup(t, "/usr/bin/restic")
	id := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	claim := func(spec store.Spec) store.Job {
		t.Helper()
		j, err := f.s.Enqueue(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, err := f.s.Claim(ctx)
		if err != nil || !ok || got.ID != j.ID {
			t.Fatalf("claim: %+v %v %v", got, ok, err)
		}
		return j
	}
	backup := claim(store.Spec{Kind: store.Backup, Repository: "test", Source: "/source"})
	if err := f.s.FinishWithSnapshot(ctx, backup.ID, store.Succeeded, "ok", id); err != nil {
		t.Fatal(err)
	}
	check := func(evidence string, verified bool) {
		t.Helper()
		row := coverageRow{Repository: "test", LastSnapshot: id}
		if err := snapshotEvidence(ctx, f.s, &row, backup.ID); err != nil {
			t.Fatal(err)
		}
		if row.Evidence != evidence || (row.VerifiedAt != nil) != verified {
			t.Fatalf("want %s, verified=%t: %+v", evidence, verified, row)
		}
	}
	catalog := func(listed string) {
		t.Helper()
		j := claim(store.Spec{Kind: store.Catalog, Repository: "test"})
		if err := f.s.FinishWithCatalog(ctx, j.ID, []store.SnapshotEntry{{ID: listed, Time: time.Now().UTC()}}); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(repo, snapshot, code string) {
		t.Helper()
		job := claim(store.Spec{Kind: store.Restore, Repository: repo, Target: "/restore/verification", Snapshot: snapshot})
		if err := f.s.Finish(ctx, job.ID, store.Succeeded, code); err != nil {
			t.Fatal(err)
		}
	}
	check("recorded_only", false)
	catalog(id)
	check("listed_in_catalog", false)
	restore("test", id, "ok")
	restore("wrong_repo", id, store.RestoreVerified)
	restore("test", other, store.RestoreVerified)
	check("listed_in_catalog", false)
	restore("test", id, store.RestoreVerified)
	check("restore_verified", true)
	catalog(other)
	check("missing_from_catalog", true)
	catalog(id)
	check("restore_verified", true)
}
