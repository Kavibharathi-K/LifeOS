package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardAssetsAreServed(t *testing.T) {
	handler := New(nil, nil, nil, Config{}).Handler()
	for _, test := range []struct {
		path        string
		contentType string
		contains    string
	}{
		{path: "/styles.css", contentType: "text/css", contains: "--green:"},
		{path: "/app.js", contentType: "text/javascript", contains: "refreshDashboard"},
		{path: "/api.js", contentType: "text/javascript", contains: "/api/v1/player/profile"},
		{path: "/login.js", contentType: "text/javascript", contains: "/api/v1/auth/"},
		{path: "/login", contentType: "text/html", contains: "Your account is private"},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if !strings.HasPrefix(response.Header().Get("Content-Type"), test.contentType) {
				t.Fatalf("content type = %q, want prefix %q",
					response.Header().Get("Content-Type"), test.contentType)
			}
			if !strings.Contains(response.Body.String(), test.contains) {
				t.Fatalf("response does not contain %q", test.contains)
			}
		})
	}
}

func TestDashboardAndAPIsRequireAuthentication(t *testing.T) {
	handler := New(nil, nil, nil, Config{}).Handler()

	dashboard := httptest.NewRecorder()
	handler.ServeHTTP(dashboard, httptest.NewRequest(http.MethodGet, "/", nil))
	if dashboard.Code != http.StatusSeeOther || dashboard.Header().Get("Location") != "/login" {
		t.Fatalf("dashboard response = %d / %q, want redirect to login",
			dashboard.Code, dashboard.Header().Get("Location"))
	}

	profile := httptest.NewRecorder()
	handler.ServeHTTP(profile, httptest.NewRequest(http.MethodGet, "/api/v1/player/profile", nil))
	if profile.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated profile status = %d, want %d", profile.Code, http.StatusUnauthorized)
	}
}
