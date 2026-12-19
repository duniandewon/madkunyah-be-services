package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func preflight(t *testing.T, origins []string, origin string) http.Header {
	t.Helper()
	h := CORS(origins)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("preflight reached the handler")
	}))
	req := httptest.NewRequest(http.MethodOptions, "/v1/pos/orders", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	return rec.Header()
}

// A browser POS sends X-Acting-Staff-Id on every acting route and
// If-None-Match on the bundle; the preflight must allow both, and ETag must
// be readable from script.
func TestCORSAllowsClientHeaders(t *testing.T) {
	h := preflight(t, []string{"https://pos.example"}, "https://pos.example")
	allowed := strings.ToLower(h.Get("Access-Control-Allow-Headers"))
	for _, want := range []string{"x-acting-staff-id", "if-none-match", "authorization", "content-type", "x-request-id"} {
		if !strings.Contains(allowed, want) {
			t.Errorf("Access-Control-Allow-Headers %q lacks %s", allowed, want)
		}
	}
	if !strings.Contains(h.Get("Access-Control-Expose-Headers"), "ETag") {
		t.Errorf("Access-Control-Expose-Headers %q lacks ETag", h.Get("Access-Control-Expose-Headers"))
	}
}

func TestCORSCredentials(t *testing.T) {
	tests := []struct {
		name      string
		origins   []string
		origin    string
		allowOrig string
		creds     string
	}{
		{"listed origin", []string{"https://shop.example", "https://dash.example"}, "https://dash.example", "https://dash.example", "true"},
		{"unlisted origin", []string{"https://shop.example"}, "https://evil.example", "", ""},
		{"wildcard never gets credentials", []string{"*"}, "https://any.example", "*", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := preflight(t, tt.origins, tt.origin)
			if got := h.Get("Access-Control-Allow-Origin"); got != tt.allowOrig {
				t.Errorf("Allow-Origin = %q, want %q", got, tt.allowOrig)
			}
			if got := h.Get("Access-Control-Allow-Credentials"); got != tt.creds {
				t.Errorf("Allow-Credentials = %q, want %q", got, tt.creds)
			}
		})
	}
}
