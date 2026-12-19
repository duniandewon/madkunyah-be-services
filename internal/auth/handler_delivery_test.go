package auth

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/duniandewon/madkunyah-be-service/internal/domain"
)

// The refresh token goes to exactly one place: the cookie for browser
// sessions, the body for native and POS sessions.
func TestRefreshTokenDelivery(t *testing.T) {
	tests := []struct {
		name       string
		aud        domain.Audience
		body       bool
		wantCookie bool
	}{
		{"staff browser", domain.AudienceStaff, false, true},
		{"customer browser", domain.AudienceCustomer, false, true},
		{"staff native", domain.AudienceStaff, true, false},
		{"customer native", domain.AudienceCustomer, true, false},
		{"pos", domain.AudiencePOS, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pair := &TokenPair{Audience: tt.aud, AccessToken: "a", AccessExpiresAt: time.Now().Add(time.Minute),
				RefreshToken: "r", RefreshExpiresAt: time.Now().Add(time.Hour), BodyDelivery: tt.body}
			rec := httptest.NewRecorder()
			resp := (&Handler{}).tokenBody(rec, pair)

			cookies := rec.Result().Cookies()
			if gotCookie := len(cookies) == 1 && cookies[0].Value == "r"; gotCookie != tt.wantCookie {
				t.Errorf("cookie set = %v (%d cookies), want %v", gotCookie, len(cookies), tt.wantCookie)
			}
			wantBody := ""
			if !tt.wantCookie {
				wantBody = "r"
			}
			if resp.RefreshToken != wantBody {
				t.Errorf("body refresh_token = %q, want %q", resp.RefreshToken, wantBody)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("token response is cacheable")
			}
		})
	}
}
