package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmergencyBatchOrderFenceAndPartial(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	regular, err := s.Enqueue(ctx, Spec{Repository: "test", Kind: Backup, Source: "/mnt/tank/normal"})
	if err != nil {
		t.Fatal(err)
	}
	specs := []Spec{{Repository: "test", Kind: Backup, Source: "/mnt/tank/documents", EmergencyPoolGUID: "123"}, {Repository: "test", Kind: Backup, Source: "/mnt/tank/photos", EmergencyPoolGUID: "123"}}
	if _, err = s.Enqueue(ctx, specs[0]); !errors.Is(err, ErrInvalid) {
		t.Fatal("ordinary enqueue accepted rescue", err)
	}
	if _, err = s.EnqueueEmergencyBatch(ctx, []Spec{specs[0], specs[0]}); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate accepted", err)
	}
	batch, err := s.EnqueueEmergencyBatch(ctx, specs)
	if err != nil || len(batch) != 2 {
		t.Fatal(batch, err)
	}
	if _, err = s.EnqueueEmergencyBatch(ctx, specs); !errors.Is(err, ErrTransition) {
		t.Fatal("second batch accepted", err)
	}
	j, ok, err := s.ClaimEmergency(ctx)
	if err != nil || !ok || j.ID != batch[0].ID {
		t.Fatal(j, ok, err)
	}
	partial := strings.Repeat("a", 64)
	if err = s.FinishEmergency(ctx, j.ID, Failed, "emergency_partial_snapshot", "", partial, 2, "bad.txt", "nested/missing.txt"); err != nil {
		t.Fatal(err)
	}
	j, err = s.Get(ctx, j.ID)
	if err != nil || j.PartialSnapshot != partial || j.OutputSnapshot != "" || j.ReadErrors != 2 || len(j.ReadErrorExamples) != 2 || j.State != Failed {
		t.Fatal(j, err)
	}
	if _, ok, err = s.ClaimEmergency(ctx); err != nil || ok {
		t.Fatal("blocked emergency executed", ok, err)
	}
	recoverJob, err := s.EnqueueRecovery(ctx, "test", true)
	if err != nil {
		t.Fatal(err)
	}
	j, ok, err = s.ClaimEmergency(ctx)
	if err != nil || !ok || j.ID != recoverJob.ID {
		t.Fatal(j, ok, err)
	}
	if err = s.Finish(ctx, j.ID, Succeeded, "ok"); err != nil {
		t.Fatal(err)
	}
	j, ok, err = s.ClaimEmergency(ctx)
	if err != nil || !ok || j.ID != batch[1].ID {
		t.Fatal(j, ok, err)
	}
	if err = s.FinishEmergency(ctx, j.ID, Succeeded, "emergency_live_snapshot", strings.Repeat("b", 64), "", 0); err != nil {
		t.Fatal(err)
	}
	if _, ok, err = s.ClaimEmergency(ctx); err != nil || ok {
		t.Fatal("ordinary backup escaped fence")
	}
	normal, err := s.Get(ctx, regular.ID)
	if err != nil || normal.State != Queued {
		t.Fatal(normal, err)
	}
	last, success, err := s.BackupHistory(ctx, "test", specs[1].Source)
	if err != nil || last != nil || success != nil {
		t.Fatal("emergency mislabeled normal coverage", last, success, err)
	}
}
func TestNormalWorkerNeverClaimsEmergency(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	_, err := s.EnqueueEmergencyBatch(ctx, []Spec{{Repository: "test", Kind: Backup, Source: "/mnt/tank/photos", EmergencyPoolGUID: "123"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Claim(ctx); ok || err != nil {
		t.Fatal("normal worker executed emergency", ok, err)
	}
}

func TestEmergencyPreflightDoesNotBlockDestination(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "state"))
	batch, err := s.EnqueueEmergencyBatch(ctx, []Spec{{Repository: "test", Kind: Backup, Source: "/mnt/tank/a", EmergencyPoolGUID: "1"}, {Repository: "test", Kind: Backup, Source: "/mnt/tank/b", EmergencyPoolGUID: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	job, ok, err := s.ClaimEmergency(ctx)
	if err != nil || !ok || job.ID != batch[0].ID {
		t.Fatal(job, ok, err)
	}
	if err = s.FinishEmergency(ctx, job.ID, Failed, "emergency_preflight_mount_unverified", "", "", 0); err != nil {
		t.Fatal(err)
	}
	job, ok, err = s.ClaimEmergency(ctx)
	if err != nil || !ok || job.ID != batch[1].ID {
		t.Fatal("preflight failure blocked unopened repository", job, ok, err)
	}
}
