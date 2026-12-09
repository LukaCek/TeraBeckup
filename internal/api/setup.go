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
	AccountRecovery bool
	OnSaved         func()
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
		var err error
		if opts.AccountRecovery {
			if input.Password != "" {
				fail(w, 400, "account_recovery_required")
				return
			}
			err = s.SaveAccountRecovery()
		} else {
			err = s.Save(input.Password)
		}
		switch {
		case err == nil:
			respond(w, 201, s.Status())
			if opts.OnSaved != nil {
				opts.OnSaved()
			}
		case errors.Is(err, wizardsetup.ErrAccountRecoveryMissing):
			fail(w, 409, "account_sign_in_required")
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
	if opts.AccountRecovery {
		mux.HandleFunc("GET /v1/setup/existing-backups", func(w http.ResponseWriter, r *http.Request) {
			if m.Status().State != "staged" {
				fail(w, 409, "enrollment_required")
				return
			}
			names, err := s.ExistingBackups(r.Context())
			if err != nil {
				fail(w, 409, "backup_list_unavailable")
				return
			}
			respond(w, 200, names)
		})
		mux.HandleFunc("POST /v1/setup/open-backup", func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				Name     string `json:"name"`
				Password string `json:"password"`
			}
			if !decode(w, r, &input) {
				return
			}
			if m.Status().State != "staged" {
				fail(w, 409, "enrollment_required")
				return
			}
			err := s.OpenExistingBackup(r.Context(), input.Name, input.Password)
			switch {
			case err == nil:
				respond(w, 201, s.Status())
				if opts.OnSaved != nil {
					opts.OnSaved()
				}
			case errors.Is(err, wizardsetup.ErrExists):
				fail(w, 409, "setup_already_configured")
			case errors.Is(err, wizardsetup.ErrInput), errors.Is(err, wizardsetup.ErrRecoveryUnavailable):
				fail(w, 422, "existing_backup_unavailable")
			default:
				fail(w, 500, "setup_save_failed")
			}
		})
	}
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
