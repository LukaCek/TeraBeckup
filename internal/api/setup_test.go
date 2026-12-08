package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/config"
	"github.com/LukaCek/TeraBeckup/internal/enrollment"
	"github.com/LukaCek/TeraBeckup/internal/repository"
	wizardsetup "github.com/LukaCek/TeraBeckup/internal/setup"
)

func TestSetupOnlyPublishesAfterVerifiedEnrollment(t *testing.T) {
	root := t.TempDir()
	state, source, restore := filepath.Join(root, "state"), filepath.Join(root, "source"), filepath.Join(root, "restore")
	for _, p := range []string{state, source, restore} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	tokenFile := filepath.Join(root, "api.token")
	if err := os.WriteFile(tokenFile, []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	plan := config.SetupPlan{Version: 1, TokenFile: tokenFile, Source: source, RestoreRoot: restore}
	wizard, err := wizardsetup.New(state, "/usr/bin/restic", "/usr/local/bin/rclone", plan)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m, err := enrollment.New(state, "/unused-test-helper")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewSetup(ctx, wizard, m, testToken)
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, "GET", "/v1/setup", "", "", 401)
	request(t, h, "GET", "/v1/setup", testToken, "", 200)
	request(t, h, "POST", "/v1/setup", testToken, `{"password":"test-password-123456"}`, 409)
	if _, err := os.Lstat(filepath.Join(state, "engine.json")); !os.IsNotExist(err) {
		t.Fatal("unverified account produced configuration")
	}
	if err := os.WriteFile(filepath.Join(state, "enrollment", "terabox-enrolled.conf"), []byte("[terabox]\ntest-only\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err = enrollment.New(state, "/unused-test-helper")
	if err != nil {
		t.Fatal(err)
	}
	h, err = NewSetup(ctx, wizard, m, testToken)
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, "POST", "/v1/setup", testToken, `{"password":"test-password-123456","source":"/mnt/tank"}`, 400)
	request(t, h, "POST", "/v1/setup", testToken, `{"password":"short"}`, 400)
	result := request(t, h, "POST", "/v1/setup", testToken, `{"password":"test-password-123456"}`, 201)
	if strings.Contains(string(result), "test-password") {
		t.Fatal("password returned over API")
	}
	request(t, h, "POST", "/v1/setup", testToken, `{"password":"replacement-password"}`, 409)
	request(t, h, "POST", "/v1/jobs", testToken, `{"kind":"backup"}`, 404)
	cfg, token, err := config.Load(filepath.Join(state, "engine.json"), state)
	if err != nil || token != testToken || len(cfg.Repositories) != 1 {
		t.Fatalf("generated config invalid: %v", err)
	}
	repo := cfg.Repositories[0]
	if repo.SourceRoots[0] != source || repo.RestoreRoot != restore || !strings.HasPrefix(repo.Location, "rclone:terabox:TeraBeckup/") {
		t.Fatal("incorrect generated repository")
	}
	if _, err := repository.New(repo, "/usr/bin/restic", "/usr/local/bin/rclone"); err != nil {
		t.Fatal(err)
	}
	pass, err := os.ReadFile(repo.PasswordFile)
	if err != nil || string(pass) != "test-password-123456\n" {
		t.Fatal("recovery password changed")
	}
	for _, p := range []string{repo.PasswordFile, filepath.Join(state, "engine.json")} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("output not private")
		}
	}
	body := request(t, h, "GET", "/v1/setup", testToken, "", 200)
	var status wizardsetup.Status
	if json.Unmarshal(body, &status) != nil || !status.Ready {
		t.Fatal("configuration not preserved")
	}
}

func TestSetupConcurrentSaveDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	source, restore := filepath.Join(root, "source"), filepath.Join(root, "restore")
	for _, p := range []string{state, source, restore, filepath.Join(state, "enrollment")} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	tokenFile := filepath.Join(root, "token")
	if err := os.WriteFile(tokenFile, []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "enrollment", "terabox-enrolled.conf"), []byte("[terabox]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wizard, err := wizardsetup.New(state, "/usr/bin/restic", "/usr/local/bin/rclone", config.SetupPlan{TokenFile: tokenFile, Source: source, RestoreRoot: restore})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	res := make(chan error, 2)
	for _, p := range []string{"test-password-one", "test-password-two"} {
		wg.Add(1)
		go func() { defer wg.Done(); res <- wizard.Save(p) }()
	}
	wg.Wait()
	close(res)
	saved, blocked := 0, 0
	for err := range res {
		switch err {
		case nil:
			saved++
		case wizardsetup.ErrExists:
			blocked++
		default:
			t.Fatal(err)
		}
	}
	if saved != 1 || blocked != 1 {
		t.Fatalf("saved=%d blocked=%d", saved, blocked)
	}
}

func TestGeneratedRecoveryIsRequiredAndStable(t *testing.T) {
	root := t.TempDir()
	state, source, restore := filepath.Join(root, "state"), filepath.Join(root, "source"), filepath.Join(root, "restore")
	for _, p := range []string{state, source, restore, filepath.Join(state, "enrollment")} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	tokenFile := filepath.Join(root, "api.token")
	if err := os.WriteFile(tokenFile, []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	plan := config.SetupPlan{Version: 1, TokenFile: tokenFile, Source: source, RestoreRoot: restore}
	wizard, err := wizardsetup.New(state, "/usr/bin/restic", "/usr/local/bin/rclone", plan)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(state, "enrollment", "terabox-enrolled.conf"), []byte("[terabox]\n# CI synthetic session\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := enrollment.New(state, "/unused-test-helper")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewSetup(context.Background(), wizard, m, testToken, SetupOptions{GeneratedRecovery: true})
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, "POST", "/v1/setup/recovery-kit", "", "{}", 401)
	request(t, h, "POST", "/v1/setup", testToken, `{"confirm_recovery_saved":true}`, 409)
	var kit, afterRestart wizardsetup.RecoveryKit
	b := request(t, h, "POST", "/v1/setup/recovery-kit", testToken, "{}", 200)
	if json.Unmarshal(b, &kit) != nil || kit.Format != "terabeckup-recovery-v1" || len(kit.Password) != 43 {
		t.Fatal("invalid recovery file")
	}
	if strings.Contains(string(b), "synthetic session") || strings.Contains(string(b), testToken) {
		t.Fatal("unrelated credential in recovery export")
	}
	fresh, err := wizardsetup.New(state, "/usr/bin/restic", "/usr/local/bin/rclone", plan)
	if err != nil {
		t.Fatal(err)
	}
	h, err = NewSetup(context.Background(), fresh, m, testToken, SetupOptions{GeneratedRecovery: true})
	if err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(request(t, h, "POST", "/v1/setup/recovery-kit", testToken, "{}", 200), &afterRestart) != nil || kit != afterRestart {
		t.Fatal("a restart invalidated the downloaded file")
	}
	request(t, h, "POST", "/v1/setup", testToken, `{"confirm_recovery_saved":false}`, 409)
	request(t, h, "POST", "/v1/setup", testToken, `{"password":"manual-is-not-allowed"}`, 400)
	output := request(t, h, "POST", "/v1/setup", testToken, `{"confirm_recovery_saved":true}`, 201)
	if strings.Contains(string(output), kit.Password) {
		t.Fatal("setup response leaked recovery key")
	}
	cfg, _, err := config.Load(filepath.Join(state, "engine.json"), state)
	if err != nil || len(cfg.Repositories) != 1 || cfg.Repositories[0].Location != kit.Repository {
		t.Fatal("recovery file points to the wrong repository")
	}
	saved, err := os.ReadFile(cfg.Repositories[0].PasswordFile)
	if err != nil || strings.TrimSpace(string(saved)) != kit.Password {
		t.Fatal("downloaded key differs from the engine key")
	}
	request(t, h, "POST", "/v1/setup/recovery-kit", testToken, "{}", 409)
	if _, err = os.Stat(filepath.Join(state, "recovery-kit.pending.json")); !os.IsNotExist(err) {
		t.Fatal("temporary export not removed")
	}
}
