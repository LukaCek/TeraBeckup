package setup

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const pendingAccountName = "account-repository.pending.json"

var accountRepository = regexp.MustCompile(`^rclone:terabox:TeraBeckup/account-v1-[0-9a-f]{32}$`)
var ErrAccountRecoveryMissing = errors.New("sign in again before completing setup")

type accountDraft struct{ Repository, Derived string }

// AccountRecoveryPassword reconstructs the Restic password from the original
// account password and the non-secret, versioned repository locator. This key
// is domain-separated from the on-disk account verifier and per repository.
func AccountRecoveryPassword(password, location string) (string, error) {
	if !accountRepository.MatchString(location) || len(password) < 16 || len(password) > 128 || strings.ContainsAny(password, "\r\n\x00") {
		return "", ErrInput
	}
	key, err := pbkdf2.Key(sha256.New, password, []byte("TeraBeckup/Restic/account-v1\x00"+location), 600000, 32)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(key), nil
}

func (s *Service) accountDraft() (accountDraft, error) {
	var d accountDraft
	path := filepath.Join(s.dir, pendingAccountName)
	info, err := os.Lstat(path)
	if err != nil {
		return d, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return d, errors.New("invalid private account repository draft")
	}
	f, err := os.Open(path)
	if err != nil {
		return d, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 4097))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil || dec.Decode(new(any)) != io.EOF {
		return d, errors.New("invalid account repository draft")
	}
	b, err := base64.RawURLEncoding.DecodeString(d.Derived)
	if err != nil || len(b) != 32 || len(d.Derived) != 43 || !accountRepository.MatchString(d.Repository) {
		return d, errors.New("invalid account repository fields")
	}
	return d, nil
}

// BindAccount runs only after a successful setup account creation or login.
// Retrying login never replaces an existing staged repository or key.
func (s *Service) BindAccount(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unconfigured(); err != nil {
		return err
	}
	if _, err := s.accountDraft(); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	nonce := make([]byte, 16)
	rand.Read(nonce)
	location := "rclone:terabox:TeraBeckup/account-v1-" + hex.EncodeToString(nonce)
	derived, err := AccountRecoveryPassword(password, location)
	if err != nil {
		return err
	}
	b, err := json.Marshal(accountDraft{Repository: location, Derived: derived})
	if err != nil {
		return err
	}
	f, err := stage(s.dir, b)
	if err != nil {
		return err
	}
	defer os.Remove(f)
	if err = os.Link(f, filepath.Join(s.dir, pendingAccountName)); errors.Is(err, os.ErrExist) {
		_, err = s.accountDraft()
		return err
	} else if err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (s *Service) SaveAccountRecovery() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unconfigured(); err != nil {
		return err
	}
	d, err := s.accountDraft()
	if errors.Is(err, os.ErrNotExist) {
		return ErrAccountRecoveryMissing
	}
	if err != nil {
		return err
	}
	if err = s.save(d.Derived, d.Repository); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(s.dir, pendingAccountName))
	return nil
}
