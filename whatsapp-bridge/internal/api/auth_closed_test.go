package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthFailsClosedWithoutKey(t *testing.T) {
	for _, tt := range []struct {
		name, key, disabled, given string
		want                       int
	}{
		{"no key configured", "", "", "", http.StatusServiceUnavailable},
		{"no key, explicit opt-out", "", "true", "", http.StatusOK},
		{"wrong key", "right", "", "wrong", http.StatusUnauthorized},
		{"right key", "right", "", "right", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("API_KEY", tt.key)
			t.Setenv("DISABLE_AUTH_CHECK", tt.disabled)
			h := AuthMiddleware(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
			r := httptest.NewRequest(http.MethodGet, "/api/health", nil)
			r.Header.Set("X-API-Key", tt.given)
			w := httptest.NewRecorder()
			h(w, r)
			if w.Code != tt.want {
				t.Errorf("got %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestClientIPTakesTheProxysOwnHop(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.7")
	if got := clientIP(r); got != "127.0.0.1" {
		t.Errorf("header honoured without TRUST_PROXY_HEADERS: %s", got)
	}
	t.Setenv("TRUST_PROXY_HEADERS", "true")
	if got := clientIP(r); got != "198.51.100.7" {
		t.Errorf("got %s, want the right-most hop", got)
	}
}
