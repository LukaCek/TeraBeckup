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

type SetupOptions struct {
	GeneratedRecovery bool
	OnSaved           func()
}

// NewSetup has no engine/store or job routes.
func NewSetup(ctx context.Context, s *wizardsetup.Service, m *enrollment.Manager, token string, options ...SetupOptions) (http.Handler, error) {
	if !tokenPattern.MatchString(token) {
		return nil, errors.New("API token must be 32-128 URL-safe characters")
	}
	var opts SetupOptions
	if len(options) > 1 {
		return nil, errors.New("at most one setup options value")
	}
	if len(options) == 1 {
		opts = options[0]
	}
	expected := sha256.Sum256([]byte(token))
	mux := http.NewServeMux()
	mux.Handle("/", setupPage())
	mux.HandleFunc("GET /v1/setup", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, s.Status()) })
	if opts.GeneratedRecovery {
		mux.HandleFunc("POST /v1/setup/recovery-kit", func(w http.ResponseWriter, r *http.Request) {
			if m.Status().State != "staged" {
				fail(w, 409, "enrollment_required")
				return
			}
			kit, err := s.PrepareRecoveryKit()
			switch {
			case errors.Is(err, wizardsetup.ErrExists):
				fail(w, 409, "setup_already_configured")
			case errors.Is(err, wizardsetup.ErrEnrollment):
				fail(w, 409, "enrollment_required")
			case err != nil:
				fail(w, 500, "recovery_kit_unavailable")
			default:
				w.Header().Set("Content-Disposition", `attachment; filename="terabeckup-recovery.json"`)
				respond(w, 200, kit)
			}
		})
	}
	mux.HandleFunc("POST /v1/setup", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Password             string `json:"password"`
			ConfirmRecoverySaved bool   `json:"confirm_recovery_saved"`
		}
		if !decode(w, r, &input) {
			return
		}
		if m.Status().State != "staged" {
			fail(w, 409, "enrollment_required")
			return
		}
		var err error
		if opts.GeneratedRecovery {
			if input.Password != "" {
				fail(w, 400, "generated_recovery_required")
				return
			}
			err = s.SaveGeneratedRecovery(input.ConfirmRecoverySaved)
		} else {
			if input.ConfirmRecoverySaved {
				fail(w, 400, "manual_recovery_required")
				return
			}
			err = s.Save(input.Password)
		}
		switch {
		case err == nil:
			respond(w, 201, s.Status())
			if opts.OnSaved != nil {
				opts.OnSaved()
			}
		case errors.Is(err, wizardsetup.ErrKitRequired):
			fail(w, 409, "recovery_kit_required")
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
