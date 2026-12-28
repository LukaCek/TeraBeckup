package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type emergencyPartialError struct{}

func (emergencyPartialError) Error() string {
	return "Restic saved a snapshot with unreadable source items"
}
func (emergencyPartialError) JobResultCode() string { return "emergency_partial_snapshot" }

// EnableEmergencySources is called only from validated administrator settings.
// Roots need not be online at setup time. Every actual rescue rechecks a
// read-only, exact ZFS mount, including its pool GUID, in the TrueNAS runner.
func (m *Manager) EnableEmergencySources(sources []string) error {
	if !m.snapshotOnly || m.config.RestoreOnly || len(sources) == 0 || len(sources) > 32 {
		return ErrConfig
	}
	allowed := map[string]bool{}
	for _, p := range sources {
		if !cleanAbsolute(p) || allowed[p] || overlaps(p, m.config.RestoreRoot) || contains(p, m.config.PasswordFile) || (m.remote && contains(p, m.config.RcloneConfig)) || (!m.remote && overlaps(p, m.config.Location)) {
			return ErrConfig
		}
		allowed[p] = true
	}
	m.emergencySources = allowed
	return nil
}

// EmergencyCapacity only queries destination metadata and never reads the source.
// A missing quota must not be interpreted as unlimited free space.
func (m *Manager) EmergencyCapacity(ctx context.Context) (uint64, error) {
	if !m.snapshotOnly || m.config.RestoreOnly {
		return 0, ErrConfig
	}
	if !m.remote {
		var st syscall.Statfs_t
		if err := syscall.Statfs(filepath.Dir(m.config.Location), &st); err != nil || st.Bsize <= 0 {
			return 0, ErrConfig
		}
		return st.Bavail * uint64(st.Bsize), nil
	}
	if err := privateFile(m.config.RcloneConfig); err != nil {
		return 0, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.rclone, "about", "terabox:", "--json", "--timeout", "15s", "--contimeout", "10s", "--retries", "1", "--low-level-retries", "1")
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + filepath.Dir(m.config.PasswordFile), "RCLONE_CONFIG=" + m.config.RcloneConfig}
	var out boundedCatalog
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil || out.overflow {
		return 0, ErrConfig
	}
	var quota struct {
		Free  *uint64 `json:"free"`
		Total *uint64 `json:"total"`
	}
	if json.Unmarshal(out.buf.Bytes(), &quota) != nil || quota.Free == nil || (quota.Total != nil && *quota.Free > *quota.Total) {
		return 0, ErrConfig
	}
	return *quota.Free, nil
}

type emergencyDestinationError struct{ code string }

func (e emergencyDestinationError) Error() string         { return e.code }
func (e emergencyDestinationError) JobResultCode() string { return e.code }

// RunEmergency is internal to the trusted TrueNAS emergency runner, after it
// attests the exact read-only mount. It never writes to the source.
func (m *Manager) RunEmergency(ctx context.Context, j store.Job, w io.Writer) error {
	if !m.snapshotOnly || j.Spec.Kind != store.Backup || j.Spec.EmergencyPoolGUID == "" || !m.emergencySources[j.Spec.Source] || !filepath.IsAbs(j.Spec.Source) {
		return ErrUnsafePath
	}
	if w == nil {
		w = io.Discard
	}
	free, err := m.EmergencyCapacity(ctx)
	if err != nil {
		return emergencyDestinationError{"emergency_destination_capacity_unavailable"}
	}
	if free == 0 {
		return emergencyDestinationError{"emergency_destination_full"}
	}
	detector := &rescueSummary{}
	err = m.run(ctx, j, io.MultiWriter(w, detector), "")
	var partial emergencyPartialError
	if err != nil && !errors.As(err, &partial) {
		return err
	}
	if detector.conflict || !store.ValidSnapshot(detector.id) {
		return emergencyUnconfirmedError{}
	}
	// Check the exact ID and the per-job emergency tags in the destination
	// using only repository metadata; never reread the failing source.
	catalog := store.Job{ID: j.ID, State: store.Running, Spec: store.Spec{Repository: m.ID(), Kind: store.Catalog}}
	var listed boundedCatalog
	if e := m.run(ctx, catalog, &listed, "", detector.id); e != nil || listed.overflow {
		return emergencyUnconfirmedError{}
	}
	var entries []struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	if json.Unmarshal(listed.buf.Bytes(), &entries) != nil || len(entries) != 1 || entries[0].ID != detector.id {
		return emergencyUnconfirmedError{}
	}
	live, job := false, false
	for _, tag := range entries[0].Tags {
		if tag == "emergency-live" {
			live = true
		}
		if tag == fmt.Sprintf("job-%d", j.ID) {
			job = true
		}
	}
	if !live || !job {
		return emergencyUnconfirmedError{}
	}
	return err
}

type emergencyUnconfirmedError struct{}

func (emergencyUnconfirmedError) Error() string {
	return "emergency snapshot not confirmed in destination catalog"
}
func (emergencyUnconfirmedError) JobResultCode() string { return "emergency_destination_unconfirmed" }

type boundedCatalog struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *boundedCatalog) Write(p []byte) (int, error) {
	if b.overflow || b.buf.Len()+len(p) > 128*1024 {
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

type rescueSummary struct {
	line           []byte
	drop, conflict bool
	id             string
}

func (s *rescueSummary) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if !s.drop && len(s.line)+len(p) <= 64*1024 {
				s.line = append(s.line, p...)
			} else {
				s.line = nil
				s.drop = true
			}
			break
		}
		if !s.drop && len(s.line)+i <= 64*1024 {
			s.line = append(s.line, p[:i]...)
			var msg struct {
				Type string `json:"message_type"`
				ID   string `json:"snapshot_id"`
			}
			if json.Unmarshal(s.line, &msg) == nil && msg.Type == "summary" && store.ValidSnapshot(msg.ID) {
				if s.id != "" && s.id != msg.ID {
					s.conflict = true
				}
				s.id = msg.ID
			}
		}
		s.line = s.line[:0]
		s.drop = false
		p = p[i+1:]
	}
	return n, nil
}
