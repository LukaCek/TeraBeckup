package api

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The operator controls where the listener is accessible, especially before
// the first account is claimed. Bootstrap itself has no pre-shared password.
const accountFile = "local-account.json"
const sessionFile = "local-session.json"
const cookieName = "tb_local_session"
const sessionLifetime = 12 * time.Hour

var accountName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,39}$`)

type localAccount struct {
	Username       string
	Salt, Password []byte
}
type localSession struct {
	Hash  [32]byte
	Until time.Time
}

type accountHandler struct {
	dir, token, stage string
	next              http.Handler
	onSetupLogin      func(string) error
	mu                sync.Mutex
	tries             int
	since             time.Time
}

// WithLocalAccount bridges an authenticated browser session to the existing
// internal bearer API without returning the internal bearer to JavaScript.
func WithLocalAccount(dir, token, stage string, next http.Handler, onSetupLogin ...func(string) error) (http.Handler, error) {
	if !tokenPattern.MatchString(token) || (stage != "setup" && stage != "dashboard") {
		return nil, errors.New("invalid local account configuration")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("invalid private account state directory")
	}
	a := &accountHandler{dir: abs, token: token, stage: stage, next: next}
	if len(onSetupLogin) > 1 || (stage != "setup" && len(onSetupLogin) > 0) {
		return nil, errors.New("invalid account setup hook")
	}
	if len(onSetupLogin) == 1 {
		a.onSetupLogin = onSetupLogin[0]
	}
	return a, nil
}

// Browsers provide Origin for state-changing requests. Bind those requests to
// this host, while allowing a reverse proxy to terminate HTTPS externally.
func requestOrigin(r *http.Request) (*url.URL, bool) {
	raw := r.Header.Get("Origin")
	origin, err := url.Parse(raw)
	if err != nil || len(r.Header.Values("Origin")) != 1 || (origin.Scheme != "http" && origin.Scheme != "https") ||
		origin.Host != r.Host || origin.Host == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" ||
		(r.TLS != nil && origin.Scheme != "https") {
		return nil, false
	}
	return origin, true
}
func secureRequest(r *http.Request) bool {
	origin, ok := requestOrigin(r)
	return r.TLS != nil || (ok && origin.Scheme == "https")
}
func (a *accountHandler) read(name string, dst any) error {
	p := filepath.Join(a.dir, name)
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return errors.New("invalid private auth record")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}
func (a *accountHandler) save(name string, value any, exclusive bool) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(a.dir, ".auth-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	final := filepath.Join(a.dir, name)
	if exclusive {
		err = os.Link(f.Name(), final)
	} else {
		err = os.Rename(f.Name(), final)
	}
	if err != nil {
		return err
	}
	d, err := os.Open(a.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func (a *accountHandler) authenticated(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 43 {
		return false
	}
	var record localSession
	if a.read(sessionFile, &record) != nil || !time.Now().Before(record.Until) {
		return false
	}
	hash := sha256.Sum256([]byte(c.Value))
	return subtle.ConstantTimeCompare(hash[:], record.Hash[:]) == 1
}
func (a *accountHandler) signIn(w http.ResponseWriter, r *http.Request) error {
	raw := base64.RawURLEncoding.EncodeToString(randBytes(32))
	until := time.Now().Add(sessionLifetime)
	if err := a.save(sessionFile, localSession{Hash: sha256.Sum256([]byte(raw)), Until: until}, false); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: raw, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secureRequest(r), Expires: until, MaxAge: int(sessionLifetime.Seconds())})
	return nil
}
func randBytes(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
func derive(password string, salt []byte) []byte {
	b, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		panic(err)
	}
	return b
}
func (a *accountHandler) limited() bool {
	if time.Since(a.since) > time.Minute {
		a.since = time.Now()
		a.tries = 0
	}
	if a.tries >= 8 {
		return true
	}
	a.tries++
	return false
}
func (a *accountHandler) status(w http.ResponseWriter, r *http.Request) {
	var acct localAccount
	err := a.read(accountFile, &acct)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, 503, "account_state_unavailable")
		return
	}
	respond(w, 200, map[string]any{"stage": a.stage, "configured": err == nil, "authenticated": err == nil && a.authenticated(r)})
}
func (a *accountHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "GET" && r.Method != "HEAD" {
		if _, ok := requestOrigin(r); !ok {
			fail(w, 403, "same_origin_required")
			return
		}
	}
	switch {
	case r.Method == "GET" && r.URL.Path == "/v1/session":
		a.status(w, r)
	case r.Method == "POST" && (r.URL.Path == "/v1/session/bootstrap" || r.URL.Path == "/v1/session/login"):
		a.mu.Lock()
		defer a.mu.Unlock()
		var supplied struct{ Username, Password, Confirmation string }
		if !decode(w, r, &supplied) {
			return
		}
		if !accountName.MatchString(supplied.Username) || len(supplied.Password) < 16 || len(supplied.Password) > 128 || strings.ContainsAny(supplied.Password, "\r\n\x00") {
			fail(w, 400, "invalid_local_credentials")
			return
		}
		var stored localAccount
		err := a.read(accountFile, &stored)
		if r.URL.Path == "/v1/session/bootstrap" {
			if a.stage != "setup" || !errors.Is(err, os.ErrNotExist) {
				fail(w, 409, "bootstrap_unavailable")
				return
			}
			if supplied.Password != supplied.Confirmation {
				fail(w, 400, "password_confirmation_mismatch")
				return
			}
			if a.limited() {
				fail(w, 429, "rate_limited")
				return
			}
			stored.Username = supplied.Username
			stored.Salt = randBytes(32)
			stored.Password = derive(supplied.Password, stored.Salt)
			if err := a.save(accountFile, stored, true); err != nil {
				fail(w, 409, "bootstrap_unavailable")
				return
			}
		} else {
			if a.limited() {
				fail(w, 429, "rate_limited")
				return
			}
			if err != nil || len(stored.Salt) != 32 || len(stored.Password) != 32 {
				fail(w, 401, "invalid_local_credentials")
				return
			}
			if subtle.ConstantTimeCompare(derive(supplied.Password, stored.Salt), stored.Password) != 1 || stored.Username != supplied.Username {
				fail(w, 401, "invalid_local_credentials")
				return
			}
		}
		if a.onSetupLogin != nil && a.onSetupLogin(supplied.Password) != nil {
			fail(w, 503, "account_repository_unavailable")
			return
		}
		if a.signIn(w, r) != nil {
			fail(w, 503, "session_unavailable")
			return
		}
		a.tries = 0
		a.statusWithAuth(w)
	case r.Method == "POST" && r.URL.Path == "/v1/session/logout":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.authenticated(r) {
			if err := os.Remove(filepath.Join(a.dir, sessionFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				fail(w, 503, "session_unavailable")
				return
			}
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secureRequest(r)})
		respond(w, 200, map[string]bool{"authenticated": false})
	default:
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if !a.authenticated(r) {
				fail(w, 401, "local_account_required")
				return
			}
			r = r.Clone(r.Context())
			r.Header.Set("Authorization", "Bearer "+a.token)
		}
		a.next.ServeHTTP(w, r)
	}
}
func (a *accountHandler) statusWithAuth(w http.ResponseWriter) {
	respond(w, 200, map[string]any{"stage": a.stage, "configured": true, "authenticated": true})
}
