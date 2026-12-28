package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

func TestEmergencyRealResticPartial(t *testing.T) {
	root := os.Getenv("TRUENAS_SIM_ROOT")
	if root == "" {
		t.Skip("requires disposable /mnt simulator root from CI")
	}
	restic, err := exec.LookPath("restic")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.MkdirTemp(root, "emergency-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(source)
	work := t.TempDir()
	restore := filepath.Join(work, "restore")
	if err = os.Mkdir(restore, 0700); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(work, "pass")
	if err = os.WriteFile(pass, []byte("synthetic-test-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, "readable.txt"), []byte("readable"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, "unreadable.txt"), []byte("unreadable"), 0000); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("partial test requires unprivileged user")
	}
	if err = os.Mkdir(filepath.Join(source, ".zfs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, ".zfs", "do-not-read"), []byte("excluded"), 0600); err != nil {
		t.Fatal(err)
	}
	c := Config{ID: "test", Location: filepath.Join(work, "repo"), PasswordFile: pass, SourceRoots: []string{source}, RestoreRoot: restore}
	m, err := New(c, restic, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.EnableSnapshotOnly(source); err != nil {
		t.Fatal(err)
	}
	if err = m.EnableEmergencySources([]string{source}); err != nil {
		t.Fatal(err)
	}
	j := store.Job{ID: 1, State: store.Running, Spec: store.Spec{Repository: "test", Kind: store.Init}}
	ctx := context.Background()
	if err = m.Run(ctx, j, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	j.ID = 2
	j.Spec = store.Spec{Repository: "test", Kind: store.Backup, Source: source, EmergencyPoolGUID: "123"}
	if err = m.Run(ctx, j, &bytes.Buffer{}); err == nil {
		t.Fatal("normal runner accepted emergency")
	}
	var out bytes.Buffer
	err = m.RunEmergency(ctx, j, &out)
	var classified interface{ JobResultCode() string }
	if !errors.As(err, &classified) || classified.JobResultCode() != "emergency_partial_snapshot" {
		t.Fatalf("expected partial, %v, %s", err, out.String())
	}
	id := ""
	for _, line := range strings.Split(out.String(), "\n") {
		var message struct {
			Type     string `json:"message_type"`
			Snapshot string `json:"snapshot_id"`
		}
		if json.Unmarshal([]byte(line), &message) == nil && message.Type == "summary" {
			id = message.Snapshot
		}
	}
	if !store.ValidSnapshot(id) {
		t.Fatal("no partial snapshot ID")
	}
	target := filepath.Join(restore, "fresh")
	j.ID = 3
	j.Spec = store.Spec{Repository: "test", Kind: store.Restore, Snapshot: id, Target: target}
	if err = m.Run(ctx, j, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "readable.txt"))
	if err != nil || string(data) != "readable" {
		t.Fatal(string(data), err)
	}
	if _, err = os.Stat(filepath.Join(target, "unreadable.txt")); !os.IsNotExist(err) {
		t.Fatal("unexpected unreadable file", err)
	}
	if _, err = os.Stat(filepath.Join(target, ".zfs")); !os.IsNotExist(err) {
		t.Fatal("snapshot dir unexpectedly included", err)
	}
}

func TestEmergencyDestinationQuota(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "rclone.conf")
	if err := os.WriteFile(cfg, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, output string
		want         uint64
		valid        bool
	}{
		{"available", `{"total":1000,"free":500}`, 500, true},
		{"full", `{"total":1000,"free":0}`, 0, true},
		{"missing", `{"total":1000}`, 0, false},
		{"negative", `{"free":-1}`, 0, false},
		{"inconsistent", `{"free":1001,"total":1000}`, 0, false},
		{"invalid", `not json`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(root, "fake-rclone-"+tc.name)
			script := "#!/bin/sh\n[ \"$1\" = about ] && [ \"$2\" = terabox: ] && [ \"$3\" = --json ] || exit 5\nprintf '%s' '" + tc.output + "'\n"
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			m := &Manager{config: Config{RcloneConfig: cfg, PasswordFile: filepath.Join(root, "pass")}, remote: true, rclone: bin, snapshotOnly: true}
			free, err := m.EmergencyCapacity(context.Background())
			if free != tc.want || (err == nil) != tc.valid {
				t.Fatalf("free=%d err=%v", free, err)
			}
		})
	}
}
