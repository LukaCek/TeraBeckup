package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/LukaCek/TeraBeckup/internal/enrollment"
	wizardsetup "github.com/LukaCek/TeraBeckup/internal/setup"
)

// NewSetup has no engine/store or job routes.
func NewSetup(ctx context.Context, s *wizardsetup.Service, m *enrollment.Manager, token string, onSaved ...func()) (http.Handler, error) {
	if !tokenPattern.MatchString(token) {
		return nil, errors.New("API token must be 32-128 URL-safe characters")
	}
	expected := sha256.Sum256([]byte(token))
	mux := http.NewServeMux()
	mux.Handle("/", setupPage())
	mux.HandleFunc("GET /v1/setup", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, s.Status()) })
	mux.HandleFunc("POST /v1/setup", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Password string `json:"password"`
		}
		if !decode(w, r, &input) {
			return
		}
		if m.Status().State != "staged" {
			fail(w, 409, "enrollment_required")
			return
		}
		switch err := s.Save(input.Password); {
		case err == nil:
			respond(w, 201, s.Status())
			for _, f := range onSaved {
				f()
			}
		case errors.Is(err, wizardsetup.ErrInput):
			fail(w, 400, "invalid_recovery_password")
		case errors.Is(err, wizardsetup.ErrEnrollment):
			fail(w, 409, "enrollment_required")
		case errors.Is(err, wizardsetup.ErrExists):
			fail(w, 409, "setup_already_configured")
		default:
			fail(w, 500, "setup_save_failed")
		}
	})
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			sum := sha256.Sum256([]byte(raw))
			if !ok || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(sum[:], expected[:]) != 1 {
				fail(w, 401, "unauthorized")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
	return WithEnrollment(ctx, protected, m, token), nil
}
