package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
)

var ErrRecoveryUnavailable = errors.New("could not open the existing backup")

type boundedOutput struct{ buf bytes.Buffer }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > (4<<20)-b.buf.Len() {
		return 0, ErrRecoveryUnavailable
	}
	return b.buf.Write(p)
}

func (s *Service) verifiedCloudConfig() (string, error) {
	path := s.enrolledPath()
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() == 0 {
		return "", ErrEnrollment
	}
	return path, nil
}

func (s *Service) ExistingBackups(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unconfigured(); err != nil {
		return nil, err
	}
	cloud, err := s.verifiedCloudConfig()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.rclone, "--config", cloud, "lsf", "--dirs-only", "terabox:TeraBeckup")
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + s.dir}
	cmd.WaitDelay = 2 * time.Second
	var out boundedOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, ErrRecoveryUnavailable
	}
	results := []string{}
	for _, line := range strings.Split(out.buf.String(), "\n") {
		name := strings.TrimSuffix(strings.TrimSuffix(line, "\r"), "/")
		if accountRepository.MatchString("rclone:terabox:TeraBeckup/" + name) {
			results = append(results, name)
		}
	}
	return results, nil
}

// OpenExistingBackup verifies the supplied password against an existing
// repository before publishing a restore-only configuration.
func (s *Service) OpenExistingBackup(ctx context.Context, name, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unconfigured(); err != nil {
		return err
	}
	cloud, err := s.verifiedCloudConfig()
	if err != nil {
		return err
	}
	location := "rclone:terabox:TeraBeckup/" + name
	derived, err := AccountRecoveryPassword(password, location)
	if err != nil {
		return err
	}
	pass, err := stage(s.dir, []byte(derived+"\n"))
	if err != nil {
		return err
	}
	defer os.Remove(pass)
	m, err := repository.New(repository.Config{
		ID: "backup", Location: location, PasswordFile: pass, RcloneConfig: cloud, RestoreRoot: s.plan.RestoreRoot, RestoreOnly: true,
	}, s.restic, s.rclone)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	var out boundedOutput
	if err = m.Run(ctx, store.Job{ID: 1, State: store.Running, Spec: store.Spec{Repository: "backup", Kind: store.Catalog}}, &out); err != nil {
		return ErrRecoveryUnavailable
	}
	var snapshots []json.RawMessage
	if json.Unmarshal(out.buf.Bytes(), &snapshots) != nil || snapshots == nil {
		return ErrRecoveryUnavailable
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.saveMode(derived, location, true); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.dir, pendingAccountName))
	return nil
}
