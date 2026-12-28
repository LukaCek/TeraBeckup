package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/LukaCek/TeraBeckup/internal/repository"
	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

type fakeEmergencyInventory []truenas.EmergencyCandidate

func (f fakeEmergencyInventory) EmergencyCandidates(context.Context) ([]truenas.EmergencyCandidate, error) {
	return f, nil
}
func TestEmergencyAPISelection(t *testing.T) {
	f := setup(t, "/usr/bin/restic")
	s := &Server{state: f.s, repos: map[string]*repository.Manager{"test": f.m}, emergencyOnly: true}
	mux := http.NewServeMux()
	s.registerEmergency(mux, fakeEmergencyInventory{
		{Repository: "test", Dataset: "tank/photos", Source: "/mnt/tank/photos", PoolGUID: "123", Available: true},
		{Repository: "test", Dataset: "tank/docs", Source: "/mnt/tank/docs", PoolGUID: "123", Available: true},
		{Repository: "test", Dataset: "tank/locked", Source: "/mnt/tank/locked", PoolGUID: "123", Available: false},
	})
	request(t, mux, "POST", "/v1/truenas/emergency", testToken, `{"repository":"test","datasets":["tank/docs"]}`, 400)
	request(t, mux, "POST", "/v1/truenas/emergency", testToken, `{"repository":"test","datasets":["tank/locked"],"confirmed":true}`, 409)
	request(t, mux, "POST", "/v1/truenas/emergency", testToken, `{"repository":"test","datasets":["tank/docs","tank/docs"],"confirmed":true}`, 400)
	request(t, mux, "POST", "/v1/truenas/emergency", testToken, `{"repository":"test","datasets":["/etc"],"confirmed":true}`, 409)
	b := request(t, mux, "POST", "/v1/truenas/emergency", testToken, `{"repository":"test","datasets":["tank/docs","tank/photos"],"confirmed":true}`, 202)
	var jobs []store.Job
	err := json.Unmarshal(b, &jobs)
	if err != nil || len(jobs) != 2 || jobs[0].Spec.Source != "/mnt/tank/docs" || jobs[1].Spec.Source != "/mnt/tank/photos" || jobs[0].Spec.EmergencyPoolGUID != "123" {
		t.Fatal(jobs, err)
	}
	// Ordinary authenticated API cannot bypass confirmation by submitting a forged rescue job.
	request(t, f.h, "POST", "/v1/jobs", testToken, `{"repository":"test","kind":"backup","source":"/mnt/tank/docs","emergency_pool_guid":"123"}`, 400)
	request(t, f.h, "GET", "/v1/truenas/emergency", testToken, "", 404)
}
