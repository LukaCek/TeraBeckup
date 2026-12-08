package setup

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const pendingKitName = "recovery-kit.pending.json"
const formatV1 = "terabeckup-recovery-v1"

var repositoryPath = regexp.MustCompile(`^rclone:terabox:TeraBeckup/[a-f0-9]{32}$`)
var ErrKitRequired = errors.New("download recovery kit before saving settings")

// RecoveryKit is a secret export, not a credential for the provider. On a
// different machine the operator must authorize the same account separately.
type RecoveryKit struct {
	Format     string `json:"format"`
	Repository string `json:"repository"`
	Password   string `json:"restic_password"`
}

func (s *Service) pendingRecoveryKit() (RecoveryKit, error) {
	var kit RecoveryKit
	p := filepath.Join(s.dir, pendingKitName)
	info, err := os.Lstat(p)
	if err != nil {
		return kit, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return kit, errors.New("invalid recovery kit staging file")
	}
	f, err := os.Open(p)
	if err != nil {
		return kit, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if d.Decode(&kit) != nil || d.Decode(new(any)) != io.EOF {
		return RecoveryKit{}, errors.New("invalid recovery kit")
	}
	raw, err := base64.RawURLEncoding.DecodeString(kit.Password)
	if err != nil || len(raw) != 32 || len(kit.Password) != 43 || kit.Format != formatV1 || !repositoryPath.MatchString(kit.Repository) {
		return RecoveryKit{}, errors.New("invalid recovery kit fields")
	}
	return kit, nil
}

// PrepareRecoveryKit is repeatable before setup is committed. A browser
// retry or service restart must not invalidate an already downloaded key.
func (s *Service) PrepareRecoveryKit() (RecoveryKit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var kit RecoveryKit
	if err := s.canPrepare(); err != nil {
		return kit, err
	}
	kit, err := s.pendingRecoveryKit()
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return kit, err
	}
	location, err := freshLocation()
	if err != nil {
		return kit, err
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return kit, err
	}
	kit = RecoveryKit{Format: formatV1, Repository: location, Password: base64.RawURLEncoding.EncodeToString(raw)}
	b, err := json.Marshal(kit)
	if err != nil {
		return RecoveryKit{}, err
	}
	staged, err := stage(s.dir, b)
	if err != nil {
		return RecoveryKit{}, err
	}
	defer os.Remove(staged)
	p := filepath.Join(s.dir, pendingKitName)
	if err = os.Link(staged, p); errors.Is(err, os.ErrExist) {
		return s.pendingRecoveryKit()
	} else if err != nil {
		return RecoveryKit{}, err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return RecoveryKit{}, err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return RecoveryKit{}, err
	}
	return kit, nil
}

func (s *Service) SaveGeneratedRecovery(confirmed bool) error {
	if !confirmed {
		return ErrKitRequired
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.canPrepare(); err != nil {
		return err
	}
	kit, err := s.pendingRecoveryKit()
	if errors.Is(err, os.ErrNotExist) {
		return ErrKitRequired
	}
	if err != nil {
		return err
	}
	if err = s.save(kit.Password, kit.Repository); err != nil {
		return err
	}
	// The engine retains its private Restic password. Do not retain a second
	// export once the setup service has published the configuration.
	_ = os.Remove(filepath.Join(s.dir, pendingKitName))
	return nil
}
