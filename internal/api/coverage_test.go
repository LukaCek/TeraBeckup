package api

import (
	"context"
	"strings"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

func TestBackupCoverageNeverInfersChildOrReboundPool(t *testing.T) {
	ctx := context.Background()
	f := setup(t, "/usr/bin/restic")
	p := func(s string) *string { return &s }
	no := false
	dataset := func(id string) truenas.DatasetInfo {
		return truenas.DatasetInfo{Dataset: truenas.Dataset{
			ID: id, Type: "FILESYSTEM", Pool: "pool", Mountpoint: p("/mnt/" + id), Locked: &no, Encrypted: &no,
		}}
	}
	selections := map[string]truenas.Selection{
		"test":    {Dataset: "pool/parent", PoolGUID: "123", Source: "/mnt/pool/parent"},
		"missing": {Dataset: "pool/missing", PoolGUID: "123", Source: "/mnt/pool/missing"},
		"rebound": {Dataset: "pool/rebound", PoolGUID: "999", Source: "/mnt/pool/rebound"},
	}
	report := truenas.Report{Supported: true,
		Pools:    []truenas.PoolInfo{{Name: "pool", GUID: "123", Health: truenas.Health{Allowed: true}}},
		Datasets: []truenas.DatasetInfo{dataset("pool"), dataset("pool/parent"), dataset("pool/parent/child"), dataset("pool/rebound")},
	}
	enqueue := func(spec store.Spec) store.Job {
		t.Helper()
		j, err := f.s.Enqueue(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	finish := func(j store.Job, state store.State, code, id string) {
		t.Helper()
		if _, ok, err := f.s.Claim(ctx); err != nil || !ok {
			t.Fatalf("claim: %v", err)
		}
		if err := f.s.FinishWithSnapshot(ctx, j.ID, state, code, id); err != nil {
			t.Fatal(err)
		}
	}
	spec := store.Spec{Repository: "test", Source: "/mnt/pool/parent", Kind: store.Backup}
	snapshot := strings.Repeat("a", 64)
	finish(enqueue(spec), store.Succeeded, "ok", snapshot)
	finish(enqueue(store.Spec{Repository: "test", Source: "/mnt/pool/parent/old", Kind: store.Backup}), store.Succeeded, "ok", strings.Repeat("b", 64))
	finish(enqueue(spec), store.Failed, "restic_failed", "")
	for i := 0; i < 105; i++ {
		enqueue(store.Spec{Repository: "other", Kind: store.Check})
	}
	rows, err := backupCoverage(ctx, f.s, report, selections)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]coverageRow{}
	for _, r := range rows {
		by[r.Dataset] = r
	}
	if len(by) != 5 || by["pool"].Status != "not_eligible" || by["pool/parent/child"].Status != "not_selected" {
		t.Fatalf("incorrect exclusion: %+v", rows)
	}
	if by["pool/missing"].Status != "selected_unavailable" || by["pool/rebound"].Status != "selected_unavailable" {
		t.Fatalf("missing or rebinding hidden: %+v", rows)
	}
	got := by["pool/parent"]
	if got.Status != "selected" || got.LatestState != store.Failed || got.LatestResult != "restic_failed" || got.LastSnapshot != snapshot || got.LastSuccessAt == nil {
		t.Fatalf("incorrect backup history: %+v", got)
	}
	report.Pools[0].Health.Allowed = false
	rows, err = backupCoverage(ctx, f.s, report, selections)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Dataset == "pool/parent" && (r.Status != "selected_blocked" || r.LastSnapshot != snapshot) {
			t.Fatalf("blocked source history not shown: %+v", r)
		}
	}
}

func TestBackupCoverageNoRecordedSnapshotIsNotSuccess(t *testing.T) {
	ctx := context.Background()
	f := setup(t, "/usr/bin/restic")
	path := "/mnt/pool/test"
	no := false
	report := truenas.Report{Supported: true, Pools: []truenas.PoolInfo{{Name: "pool", GUID: "123", Health: truenas.Health{Allowed: true}}}, Datasets: []truenas.DatasetInfo{{Dataset: truenas.Dataset{ID: "pool/test", Pool: "pool", Type: "FILESYSTEM", Mountpoint: &path, Locked: &no, Encrypted: &no}}}}
	selections := map[string]truenas.Selection{"test": {Dataset: "pool/test", PoolGUID: "123", Source: path}}
	rows, err := backupCoverage(ctx, f.s, report, selections)
	if err != nil || len(rows) != 1 || rows[0].Status != "selected" || rows[0].LatestState != "" || rows[0].LastSnapshot != "" {
		t.Fatalf("no attempts: %+v, %v", rows, err)
	}
	if _, err = f.s.Enqueue(ctx, store.Spec{Repository: "test", Source: path, Kind: store.Backup}); err != nil {
		t.Fatal(err)
	}
	rows, err = backupCoverage(ctx, f.s, report, selections)
	if err != nil || len(rows) != 1 || rows[0].LatestState != store.Queued || rows[0].LastSnapshot != "" {
		t.Fatalf("not yet verified: %+v, %v", rows, err)
	}
}
