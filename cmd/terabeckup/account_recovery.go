package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/setup"
	"github.com/LukaCek/TeraBeckup/internal/store"
)

// Lists or restores an account-bound repository on a clean machine without
// the old app state. The original password is never used as a CLI argument.
func recoverAccount(ctx context.Context, location, cloudConfig, restoreRoot, snapshot, target, restic, rclone string, in io.Reader, out io.Writer) error {
	if location == "" || cloudConfig == "" || restoreRoot == "" {
		return errors.New("account-restore requires -account-repo, -rclone-config and an existing -restore-root")
	}
	if (snapshot == "") != (target == "") {
		return errors.New("provide both -snapshot and -restore-folder, or neither to list snapshots")
	}
	if target != "" && (target == "." || target == ".." || filepath.Base(target) != target || strings.HasPrefix(target, ".")) {
		return errors.New("restore-folder must be a single new directory name")
	}
	original, err := io.ReadAll(io.LimitReader(in, 131))
	if err != nil {
		return err
	}
	if len(original) > 129 {
		return errors.New("invalid account password length")
	}
	derived, err := setup.AccountRecoveryPassword(strings.TrimSuffix(string(original), "\n"), location)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "terabeckup-account-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	source := filepath.Join(dir, "empty-source")
	if err = os.Mkdir(source, 0700); err != nil {
		return err
	}
	pass := filepath.Join(dir, "password")
	if err = os.WriteFile(pass, []byte(derived+"\n"), 0600); err != nil {
		return err
	}
	m, err := repository.New(repository.Config{
		ID: "account-recovery", Location: location, PasswordFile: pass, RcloneConfig: cloudConfig, SourceRoots: []string{source}, RestoreRoot: restoreRoot,
	}, restic, rclone)
	if err != nil {
		return err
	}
	spec := store.Spec{Repository: "account-recovery", Kind: store.Catalog}
	if target != "" {
		spec.Kind = store.Restore
		spec.Snapshot = snapshot
		spec.Target = filepath.Join(restoreRoot, target)
	}
	if err = m.ValidateSpec(spec); err != nil {
		return err
	}
	return m.Run(ctx, store.Job{ID: 1, State: store.Running, Spec: spec}, out)
}
