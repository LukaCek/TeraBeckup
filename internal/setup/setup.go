// Package setup publishes a fresh local engine config without running jobs or
// touching a remote repository. The normal engine still validates all inputs.
package setup

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/LukaCek/TeraBeckup/internal/config"
	"github.com/LukaCek/TeraBeckup/internal/repository"
)

const configName = "engine.json"
const passwordName = "restic.password"

var ErrExists = errors.New("setup output already exists")
var ErrInput = errors.New("invalid recovery password")
var ErrEnrollment = errors.New("verified TeraBox enrollment is required")

type Service struct {
	mu                  sync.Mutex
	dir, restic, rclone string
	plan                config.SetupPlan
}

type Status struct {
	Source      string `json:"source"`
	RestoreRoot string `json:"restore_root"`
	Ready       bool   `json:"configured"`
}

func New(dir, restic, rclone string, p config.SetupPlan) (*Service, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("setup requires a private state directory")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return nil, errors.New("setup state path must not use symlinks")
	}
	for _, path := range []string{p.Source, p.RestoreRoot} {
		real, err = filepath.EvalSymlinks(path)
		if err != nil || real != path || !filepath.IsAbs(path) || path == "/" {
			return nil, errors.New("invalid setup data root")
		}
	}
	if p.TrueNAS != nil {
		if err = p.TrueNAS.Validate([]repository.Config{{ID: "backup", SourceRoots: []string{p.Source}, RestoreRoot: p.RestoreRoot}}); err != nil {
			return nil, err
		}
	}
	return &Service{dir: dir, restic: restic, rclone: rclone, plan: p}, nil
}

func (s *Service) Status() Status {
	_, err := os.Lstat(filepath.Join(s.dir, configName))
	return Status{Source: s.plan.Source, RestoreRoot: s.plan.RestoreRoot, Ready: err == nil}
}

func (s *Service) Save(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(password) < 16 || len(password) > 256 {
		return ErrInput
	}
	// Restic's password file is line-based and trims whitespace.
	for _, c := range password {
		if c < 33 || c > 126 {
			return ErrInput
		}
	}
	suffix := make([]byte, 16)
	rand.Read(suffix)
	return s.save(password, "rclone:terabox:TeraBeckup/"+hex.EncodeToString(suffix))
}

func (s *Service) unconfigured() error {
	for _, name := range []string{configName, passwordName} {
		if _, err := os.Lstat(filepath.Join(s.dir, name)); !errors.Is(err, os.ErrNotExist) {
			return ErrExists
		}
	}
	return nil
}

func (s *Service) enrolledPath() string {
	return filepath.Join(s.dir, "enrollment", "terabox-enrolled.conf")
}

func (s *Service) save(password, location string) error {
	return s.saveMode(password, location, false)
}

func (s *Service) saveMode(password, location string, restoreOnly bool) error {
	if err := s.unconfigured(); err != nil {
		return err
	}
	enrolled := s.enrolledPath()
	if _, err := os.Lstat(enrolled); err != nil {
		return ErrEnrollment
	}
	cfg := config.Config{Version: 1, TokenFile: s.plan.TokenFile, TrueNAS: s.plan.TrueNAS, Repositories: []repository.Config{{
		ID: "backup", Location: location, RcloneConfig: enrolled,
		PasswordFile: filepath.Join(s.dir, passwordName), SourceRoots: []string{s.plan.Source}, RestoreRoot: s.plan.RestoreRoot,
	}}}
	if restoreOnly {
		cfg.TrueNAS = nil
		cfg.Repositories[0].SourceRoots = []string{}
		cfg.Repositories[0].RestoreOnly = true
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	pass, err := stage(s.dir, []byte(password+"\n"))
	if err != nil {
		return err
	}
	defer os.Remove(pass)
	staged, err := stage(s.dir, append(data, '\n'))
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	// Validate the same paths and options the engine will use, before publishing config.
	if _, _, err = config.Load(staged, s.dir); err != nil {
		return err
	}
	validate := cfg.Repositories[0]
	validate.PasswordFile = pass
	if _, err = repository.New(validate, s.restic, s.rclone); err != nil {
		return err
	}
	finalPass := cfg.Repositories[0].PasswordFile
	if err = os.Link(pass, finalPass); err != nil {
		return err
	}
	if err = os.Link(staged, filepath.Join(s.dir, configName)); err != nil {
		_ = os.Remove(finalPass)
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func stage(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".setup-")
	if err != nil {
		return "", err
	}
	name := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}
