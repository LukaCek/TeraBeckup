package truenas

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type emergencyAPI interface {
	Datasets(context.Context) ([]Dataset, error)
	Pools(context.Context) ([]Pool, error)
	StorageAlerts(context.Context) ([]StorageAlert, error)
}
type emergencyBackup interface {
	RunEmergency(context.Context, store.Job, io.Writer) error
}

type EmergencyRunner struct {
	api     emergencyAPI
	base    emergencyBackup
	allowed []Selection
	verify  func(string, string) error
	poll    time.Duration
}

func (r *Runner) EnableEmergency(client *Client, base emergencyBackup, sources []Selection) error {
	if client == nil || base == nil || len(sources) == 0 {
		return errors.New("invalid emergency configuration")
	}
	for _, s := range sources {
		if s.Validate() != nil {
			return errors.New("invalid emergency selection")
		}
	}
	r.emergency = &EmergencyRunner{api: client, base: base, allowed: append([]Selection(nil), sources...), verify: verifyEmergencyMount, poll: 15 * time.Second}
	return nil
}

// Explicit emergency mode permits only readable ONLINE or DEGRADED pools with
// known identity and no active scrub/resilver/expansion. This is not a clean
// health report or an assertion the disks are safe. No pool operation is sent.
func emergencyPool(s Selection, pools []Pool) (Pool, error) {
	var found *Pool
	for i := range pools {
		if pools[i].Name != strings.SplitN(s.Dataset, "/", 2)[0] {
			continue
		}
		if found != nil {
			return Pool{}, jobError("emergency_pool_unknown")
		}
		found = &pools[i]
	}
	if found == nil || found.GUID != s.PoolGUID || found.Healthy == nil || found.Warning == nil {
		return Pool{}, jobError("emergency_pool_unknown")
	}
	if found.Status != "ONLINE" && found.Status != "DEGRADED" {
		return Pool{}, jobError("emergency_pool_unavailable")
	}
	if found.Status == "ONLINE" && !*found.Healthy {
		return Pool{}, jobError("emergency_pool_unknown")
	}
	if !idle(found.Scan) || !idle(found.Expand) {
		return Pool{}, jobError("emergency_pool_busy")
	}
	return *found, nil
}

// Reject nested mounts rather than relying solely on Restic's device boundary.
// This includes nested writable bind mounts and surprise subdatasets. Mount
// individual child datasets explicitly, not the whole pool.
func verifyEmergencyMountinfo(r io.Reader, path, source string) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	matches := 0
	for scanner.Scan() {
		left, right, ok := strings.Cut(scanner.Text(), " - ")
		if !ok {
			continue
		}
		a, b := strings.Fields(left), strings.Fields(right)
		if len(a) < 6 || len(b) < 3 {
			continue
		}
		point := mountEscapes.Replace(a[4])
		if strings.HasPrefix(point, path+"/") {
			return ErrMount
		}
		if point != path {
			continue
		}
		matches++
		if a[3] != "/" || b[0] != "zfs" || mountEscapes.Replace(b[1]) != source || !readOnly(a[5]) {
			return ErrMount
		}
	}
	if scanner.Err() != nil || matches != 1 {
		return ErrMount
	}
	return nil
}
func verifyEmergencyMount(path, source string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return ErrMount
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return ErrMount
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return ErrMount
	}
	defer f.Close()
	return verifyEmergencyMountinfo(f, path, source)
}
func alertFingerprint(alerts []StorageAlert) string {
	// Track changes in broad storage-alert metadata during a live rescue. Existing
	// warnings are accepted only in the explicitly confirmed emergency mode.
	keys := make([]string, 0, len(alerts))
	for _, a := range alerts {
		if storageRelated(a) {
			keys = append(keys, a.Class+"|"+a.Source+"|"+a.Level)
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}
func (r *EmergencyRunner) preflight(ctx context.Context, s Selection) (Pool, string, error) {
	list, err := r.api.Datasets(ctx)
	if err != nil {
		return Pool{}, "", jobError("emergency_inventory_unavailable")
	}
	if _, err := Select(list, s); err != nil {
		return Pool{}, "", jobError("emergency_dataset_unavailable")
	}
	pools, err := r.api.Pools(ctx)
	if err != nil {
		return Pool{}, "", jobError("emergency_inventory_unavailable")
	}
	p, err := emergencyPool(s, pools)
	if err != nil {
		return Pool{}, "", err
	}
	if err = r.verify(s.Source, s.Dataset); err != nil {
		return Pool{}, "", jobError("emergency_mount_unverified")
	}
	alerts, err := r.api.StorageAlerts(ctx)
	if err != nil {
		return Pool{}, "", jobError("emergency_alerts_unavailable")
	}
	return p, alertFingerprint(alerts), nil
}
func (r *EmergencyRunner) Run(ctx context.Context, j store.Job, w io.Writer) error {
	var chosen *Selection
	for i := range r.allowed {
		if r.allowed[i].Source == j.Spec.Source && r.allowed[i].PoolGUID == j.Spec.EmergencyPoolGUID {
			chosen = &r.allowed[i]
			break
		}
	}
	if chosen == nil || j.Spec.Kind != store.Backup || j.Spec.Validate() != nil {
		return jobError("emergency_preflight_selection_invalid")
	}
	initial, alerts, err := r.preflight(ctx, *chosen)
	if err != nil {
		return jobError("emergency_preflight_" + strings.TrimPrefix(err.Error(), "emergency_"))
	}
	runCtx, stopRun := context.WithCancel(ctx)
	defer stopRun()
	monitorCtx, stopMonitor := context.WithCancel(ctx)
	defer stopMonitor()
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(r.poll)
		defer ticker.Stop()
		for {
			select {
			case <-monitorCtx.Done():
				done <- nil
				return
			case <-ticker.C:
				pool, newAlerts, e := r.preflight(monitorCtx, *chosen)
				if monitorCtx.Err() != nil {
					done <- nil
					return
				}
				if e != nil || pool.Status != initial.Status || newAlerts != alerts {
					stopRun()
					done <- jobError("emergency_health_changed")
					return
				}
			}
		}
	}()
	err = r.base.RunEmergency(runCtx, j, w)
	stopMonitor()
	if monitorErr := <-done; monitorErr != nil {
		return monitorErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type EmergencyCandidate struct {
	Repository string `json:"repository"`
	Backend    string `json:"backend,omitempty"`
	Dataset    string `json:"dataset"`
	PoolGUID   string `json:"pool_guid"`
	Source     string `json:"source"`
	PoolStatus string `json:"pool_status,omitempty"`
	UsedBytes  *int64 `json:"used_bytes,omitempty"`
	Available  bool   `json:"available"`
	Reason     string `json:"reason"`
}

func usedBytes(raw json.RawMessage) *int64 {
	var property struct {
		Raw json.RawMessage `json:"rawvalue"`
	}
	if json.Unmarshal(raw, &property) != nil || len(property.Raw) == 0 {
		return nil
	}
	var str string
	if json.Unmarshal(property.Raw, &str) != nil {
		str = string(property.Raw)
	}
	n, err := strconv.ParseInt(str, 10, 64)
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

// Inventory is metadata only; no recursive walk of a degraded source.
func (i *Inventory) EmergencyCandidates(ctx context.Context) ([]EmergencyCandidate, error) {
	if !i.EmergencyEnabled() {
		return nil, errors.New("emergency mode not enabled")
	}
	v, err := i.client.Version(ctx)
	if err != nil || !SupportedVersion(v) {
		return nil, errors.New("unsupported or unavailable TrueNAS")
	}
	ds, err := i.client.Datasets(ctx)
	if err != nil {
		return nil, err
	}
	pools, err := i.client.Pools(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = i.client.StorageAlerts(ctx); err != nil {
		return nil, err
	}
	out := []EmergencyCandidate{}
	for repo, selections := range i.emergency {
		_, pending, jerr := i.journal.Pending(repo)
		for _, s := range selections {
			c := EmergencyCandidate{Repository: repo, Dataset: s.Dataset, PoolGUID: s.PoolGUID, Source: s.Source, Reason: "emergency_dataset_unavailable"}
			d, e := Select(ds, s)
			if e == nil {
				c.UsedBytes = usedBytes(d.Used)
				p, e := emergencyPool(s, pools)
				if e != nil {
					c.Reason = e.Error()
				} else {
					c.PoolStatus = p.Status
					switch {
					case jerr != nil || pending:
						c.Reason = "truenas_snapshot_pending"
					case i.emergencyVerify(s.Source, s.Dataset) != nil:
						c.Reason = "emergency_mount_unverified"
					default:
						c.Available = true
						c.Reason = "ready"
					}
				}
			}
			out = append(out, c)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		return out[a].Dataset < out[b].Dataset || out[a].Dataset == out[b].Dataset && out[a].Repository < out[b].Repository
	})
	return out, nil
}
