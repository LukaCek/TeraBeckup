package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
)

type rescueNAS struct {
	status      atomic.Int32
	poolGUID    string
	busy        bool
	unavailable bool
}

func (n *rescueNAS) Datasets(context.Context) ([]Dataset, error) {
	if n.unavailable {
		return nil, errors.New("offline")
	}
	return []Dataset{goodDataset()}, nil
}
func (n *rescueNAS) Pools(context.Context) ([]Pool, error) {
	state := "DEGRADED"
	health := false
	switch n.status.Load() {
	case 1:
		state = "ONLINE"
		health = true
	case 2:
		state = "FAULTED"
	}
	scan := json.RawMessage("null")
	if n.busy {
		scan = json.RawMessage(`{"state":"SCANNING"}`)
	}
	return []Pool{{Name: "tank", GUID: n.poolGUID, Status: state, Healthy: &health, Warning: ptr(!health), Scan: scan, Expand: json.RawMessage("null")}}, nil
}
func (n *rescueNAS) StorageAlerts(context.Context) ([]StorageAlert, error) {
	return []StorageAlert{{Class: "VolumeStatus", Level: "WARNING"}}, nil
}

type rescueCopy struct {
	calls int
	run   func(context.Context) error
}

func (b *rescueCopy) RunEmergency(ctx context.Context, _ store.Job, _ io.Writer) error {
	b.calls++
	if b.run != nil {
		return b.run(ctx)
	}
	return nil
}
func TestEmergencyRunnerOnlyKnownReadablePool(t *testing.T) {
	for _, name := range []string{"degraded", "healthy", "offline", "wrong_guid", "faulted", "busy", "mount", "health_change", "unapproved"} {
		t.Run(name, func(t *testing.T) {
			n := &rescueNAS{poolGUID: "123"}
			b := &rescueCopy{}
			r := &EmergencyRunner{api: n, base: b, allowed: []Selection{{Dataset: "tank/photos", Source: "/mnt/tank/photos", PoolGUID: "123"}}, verify: func(string, string) error { return nil }, poll: time.Millisecond}
			j := store.Job{ID: 1, State: store.Running, Spec: store.Spec{Repository: "backup", Kind: store.Backup, Source: "/mnt/tank/photos", EmergencyPoolGUID: "123"}}
			switch name {
			case "healthy":
				n.status.Store(1)
			case "faulted":
				n.status.Store(2)
			case "offline":
				n.unavailable = true
			case "wrong_guid":
				n.poolGUID = "999"
			case "busy":
				n.busy = true
			case "mount":
				r.verify = func(string, string) error { return ErrMount }
			case "unapproved":
				j.Spec.Source = "/mnt/tank/other"
			case "health_change":
				b.run = func(ctx context.Context) error { n.status.Store(2); <-ctx.Done(); return ctx.Err() }
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := r.Run(ctx, j, io.Discard)
			if name == "degraded" || name == "healthy" {
				if err != nil || b.calls != 1 {
					t.Fatal(err, b.calls)
				}
			} else {
				if err == nil {
					t.Fatal("unsafe rescue accepted")
				}
				if name != "health_change" && b.calls != 0 {
					t.Fatal("read of unsafe source")
				}
				if name == "health_change" && b.calls != 1 {
					t.Fatal("monitor didn't run")
				}
			}
		})
	}
}
func TestEmergencyMountProof(t *testing.T) {
	ro := "42 1 0:44 / /mnt/tank/photos ro,nosuid - zfs tank/photos rw,xattr\n"
	if err := verifyEmergencyMountinfo(strings.NewReader(ro), "/mnt/tank/photos", "tank/photos"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", strings.Replace(ro, "ro,nosuid", "rw,nosuid", 1), strings.Replace(ro, "- zfs", "- ext4", 1), strings.Replace(ro, "tank/photos rw", "tank/other rw", 1), ro + ro, ro + "43 42 0:44 / /mnt/tank/photos/private rw - zfs tank/other rw\n"} {
		if err := verifyEmergencyMountinfo(strings.NewReader(bad), "/mnt/tank/photos", "tank/photos"); err == nil {
			t.Fatal("unsafe mount passed", bad)
		}
	}
}
func TestEmergencySizeIsMetadataOnly(t *testing.T) {
	n := usedBytes(json.RawMessage(`{"rawvalue":"1024"}`))
	if n == nil || *n != 1024 {
		t.Fatal(n)
	}
	if usedBytes(json.RawMessage(`{"rawvalue":"-7"}`)) != nil || usedBytes(nil) != nil {
		t.Fatal("invalid size")
	}
}
