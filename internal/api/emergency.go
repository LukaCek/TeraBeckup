package api

import (
	"context"
	"net/http"
	"time"

	"github.com/LukaCek/TeraBeckup/internal/store"
	"github.com/LukaCek/TeraBeckup/internal/truenas"
)

type emergencyInventory interface {
	EmergencyCandidates(context.Context) ([]truenas.EmergencyCandidate, error)
}
type emergencyInput struct {
	Repository string   `json:"repository"`
	Datasets   []string `json:"datasets"`
	Confirmed  bool     `json:"confirmed"`
}

func (s *Server) registerEmergency(mux *http.ServeMux, inventory emergencyInventory) {
	mux.HandleFunc("GET /v1/truenas/emergency", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		rows, err := inventory.EmergencyCandidates(ctx)
		if err != nil {
			fail(w, 503, "emergency_inventory_unavailable")
			return
		}
		for n := range rows {
			if m := s.repos[rows[n].Repository]; m != nil {
				rows[n].Backend = m.Info().Backend
			}
		}
		respond(w, 200, rows)
	})
	mux.HandleFunc("GET /v1/truenas/emergency/capacity", func(w http.ResponseWriter, r *http.Request) {
		m := s.repos[r.URL.Query().Get("repository")]
		if m == nil || m.Info().RestoreOnly {
			fail(w, 400, "invalid_destination")
			return
		}
		free, err := m.EmergencyCapacity(r.Context())
		if err != nil {
			fail(w, 503, "emergency_destination_capacity_unavailable")
			return
		}
		respond(w, 200, map[string]uint64{"free_bytes": free})
	})
	mux.HandleFunc("POST /v1/truenas/emergency", func(w http.ResponseWriter, r *http.Request) {
		var input emergencyInput
		if !decode(w, r, &input) {
			return
		}
		if !input.Confirmed || len(input.Datasets) == 0 || len(input.Datasets) > 32 {
			fail(w, 400, "explicit_rescue_confirmation_required")
			return
		}
		m := s.repos[input.Repository]
		if m == nil || m.Info().RestoreOnly {
			fail(w, 400, "invalid_destination")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		rows, err := inventory.EmergencyCandidates(ctx)
		if err != nil {
			fail(w, 503, "emergency_inventory_unavailable")
			return
		}
		specs := make([]store.Spec, 0, len(input.Datasets))
		seen := map[string]bool{}
		for _, id := range input.Datasets {
			if seen[id] {
				fail(w, 400, "duplicate_dataset")
				return
			}
			seen[id] = true
			var chosen *truenas.EmergencyCandidate
			for n := range rows {
				row := &rows[n]
				if row.Repository == input.Repository && row.Dataset == id && row.Available {
					chosen = row
					break
				}
			}
			if chosen == nil {
				fail(w, 409, "emergency_dataset_not_ready")
				return
			}
			specs = append(specs, store.Spec{Repository: input.Repository, Kind: store.Backup, Source: chosen.Source, EmergencyPoolGUID: chosen.PoolGUID})
		}
		jobs, err := s.state.EnqueueEmergencyBatch(ctx, specs)
		if err != nil {
			dbError(w, err)
			return
		}
		respond(w, 202, jobs)
	})
}
