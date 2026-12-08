package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/setup"
)

const fixtureAccountRepo = "rclone:terabox:TeraBeckup/account-v1-0123456789abcdef0123456789abcdef"
const fixtureAccountPassword = "An example Bitwarden password"

func TestAccountRestoreIndependentOfOldApplicationState(t *testing.T) {
	restic, err := exec.LookPath("restic")
	if err != nil {
		if os.Getenv("REQUIRE_RESTIC") == "1" {
			t.Fatal(err)
		}
		t.Skip("restic not installed")
	}
	root := t.TempDir()
	repository := filepath.Join(root, "repository")
	secret, err := setup.AccountRecoveryPassword(fixtureAccountPassword, fixtureAccountRepo)
	if err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(root, "old-password-file")
	cloud := filepath.Join(root, "synthetic-rclone.conf")
	if err = os.WriteFile(pass, []byte(secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cloud, []byte("[terabox]\n# synthetic credential; no network\n"), 0600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "proof.txt")
	if err = os.WriteFile(source, []byte("independent recovery proof\n"), 0600); err != nil {
		t.Fatal(err)
	}
	restore := filepath.Join(root, "restore")
	if err = os.Mkdir(restore, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(restic, append([]string{"--no-cache", "--repo", repository, "--password-file", pass}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("restic: %v: %s", err, out)
		}
	}
	run("init")
	run("backup", source)
	if err = os.Remove(pass); err != nil {
		t.Fatal(err)
	}
	// Replace only the cloud transport with a local repository. Real Restic
	// must unlock the same encrypted data using the reconstructed password.
	shim := filepath.Join(root, "restic-test")
	fixture := fmt.Sprintf("#!/bin/sh\nset -eu\ntest \"$3\" = '%s'\nkey=$5\nshift 11\nexec '%s' --no-cache --repo '%s' --password-file \"$key\" \"$@\"\n", fixtureAccountRepo, restic, repository)
	if err = os.WriteFile(shim, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctx := context.Background()
	if err = recoverAccount(ctx, fixtureAccountRepo, cloud, restore, "", "", shim, "/usr/local/bin/rclone", strings.NewReader(fixtureAccountPassword+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var snapshots []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(out.Bytes(), &snapshots) != nil || len(snapshots) != 1 {
		t.Fatal("could not list existing snapshots")
	}
	if err = recoverAccount(ctx, fixtureAccountRepo, cloud, restore, snapshots[0].ID, "new", shim, "/usr/local/bin/rclone", strings.NewReader(fixtureAccountPassword+"\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(filepath.Join(restore, "new", strings.TrimPrefix(source, "/")))
	if err != nil || string(restored) != "independent recovery proof\n" {
		t.Fatal("restored file differs")
	}
	if err = recoverAccount(ctx, fixtureAccountRepo, cloud, restore, "", "", shim, "/usr/local/bin/rclone", strings.NewReader("A different local account password\n"), io.Discard); err == nil {
		t.Fatal("incorrect original password unlocked repository")
	}
}
