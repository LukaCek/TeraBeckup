package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAccountBootstrapAndSessionAcrossSetupHandoff(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("wrong internal token")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	setup, err := WithLocalAccount(dir, testToken, "setup", next)
	if err != nil {
		t.Fatal(err)
	}
	get := func(h http.Handler, method, path, host, origin, body string, c *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	testCred := `{"username":"owner","password":"testing-only-admin-1234","confirmation":"testing-only-admin-1234"}`
	get(setup, "POST", "/v1/session/bootstrap", "127.0.0.1:8080", "https://example.invalid", testCred, nil, 403)
	get(setup, "GET", "/v1/setup", "127.0.0.1:8080", "", "", nil, 401)
	get(setup, "POST", "/v1/session/bootstrap", "127.0.0.1:8080", "http://127.0.0.1:8080", `{"username":"owner","password":"testing-only-admin-1234","confirmation":"wrong-password-confirmation"}`, nil, 400)
	first := get(setup, "POST", "/v1/session/bootstrap", "127.0.0.1:8080", "http://127.0.0.1:8080", testCred, nil, 200)
	cookies := first.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("missing protected cookie")
	}
	b, err := os.ReadFile(filepath.Join(dir, accountFile))
	if err != nil || strings.Contains(string(b), "testing-only-admin") {
		t.Fatal("password was not hashed")
	}
	b, err = os.ReadFile(filepath.Join(dir, sessionFile))
	if err != nil || strings.Contains(string(b), cookies[0].Value) {
		t.Fatal("session was stored in plaintext")
	}
	get(setup, "POST", "/v1/session/bootstrap", "127.0.0.1:8080", "http://127.0.0.1:8080", testCred, nil, 409)
	engine, err := WithLocalAccount(dir, testToken, "dashboard", next)
	if err != nil {
		t.Fatal(err)
	}
	get(engine, "GET", "/v1/jobs", "127.0.0.1:8080", "", "", cookies[0], 204)
	get(engine, "POST", "/v1/jobs", "127.0.0.1:8080", "https://example.invalid", "{}", cookies[0], 403)
	get(engine, "POST", "/v1/session/logout", "127.0.0.1:8080", "http://127.0.0.1:8080", "", cookies[0], 200)
	get(engine, "GET", "/v1/jobs", "127.0.0.1:8080", "", "", cookies[0], 401)
	get(engine, "POST", "/v1/session/bootstrap", "127.0.0.1:8080", "http://127.0.0.1:8080", testCred, nil, 409)
	get(engine, "POST", "/v1/session/login", "127.0.0.1:8080", "http://127.0.0.1:8080", testCred, nil, 200)
}

func TestBrowserCanUseNonLoopbackHostAndHTTPSProxyCookie(t *testing.T) {
	next := http.NotFoundHandler()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	h, err := WithLocalAccount(dir, testToken, "setup", next)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://box.example/v1/session/bootstrap", strings.NewReader(`{"username":"owner","password":"test-account-password","confirmation":"test-account-password"}`))
	r.Header.Set("Origin", "https://box.example")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	cs := w.Result().Cookies()
	if w.Code != 200 || len(cs) != 1 || !cs[0].Secure {
		t.Fatalf("HTTPS proxy cookie: %d %+v", w.Code, cs)
	}
}
