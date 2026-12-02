package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lifeos/internal/auth"
)

func TestSameOriginRequiresMatchingHostAndSecureScheme(t *testing.T) {
	for _, test := range []struct {
		name         string
		host         string
		origin       string
		requireHTTPS bool
		want         bool
	}{
		{name: "same http origin", host: "localhost:8080", origin: "http://localhost:8080", want: true},
		{name: "same https origin", host: "lifeos.example", origin: "https://lifeos.example", requireHTTPS: true, want: true},
		{name: "cross origin", host: "lifeos.example", origin: "https://attacker.example", requireHTTPS: true},
		{name: "insecure origin", host: "lifeos.example", origin: "http://lifeos.example", requireHTTPS: true},
		{name: "missing origin", host: "lifeos.example"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "http://"+test.host+"/", nil)
			request.Host = test.host
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			if got := sameOrigin(request, test.requireHTTPS); got != test.want {
				t.Fatalf("sameOrigin() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestAuthRateLimiterExpiresAttempts(t *testing.T) {
	limiter := newAuthRateLimiter()
	now := time.Date(2026, time.November, 26, 0, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return now }

	if !limiter.allow("login:127.0.0.1", 2, time.Minute) ||
		!limiter.allow("login:127.0.0.1", 2, time.Minute) {
		t.Fatal("limiter rejected an attempt before reaching its limit")
	}
	if limiter.allow("login:127.0.0.1", 2, time.Minute) {
		t.Fatal("limiter accepted an attempt over its limit")
	}
	now = now.Add(time.Minute)
	if !limiter.allow("login:127.0.0.1", 2, time.Minute) {
		t.Fatal("limiter did not expire an old attempt")
	}
}

func TestClientIPIgnoresUntrustedForwardedHeaders(t *testing.T) {
	server := New(nil, nil, nil, Config{})
	request := httptest.NewRequest("GET", "http://localhost/", nil)
	request.RemoteAddr = "192.0.2.15:4321"
	request.Header.Set("X-Forwarded-For", "203.0.113.99")
	if got := server.clientIP(request); got != "192.0.2.15" {
		t.Fatalf("clientIP() = %q, want peer address", got)
	}
}

func TestLoginCookieAndCSRFProtection(t *testing.T) {
	store := newTestAuthStore()
	authService, err := auth.NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := authService.Bootstrap(context.Background(), "secure-user", "correct-horse-18"); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	handler := New(nil, authService, logger, Config{SecureCookies: true}).Handler()

	login := httptest.NewRecorder()
	loginRequest := httptest.NewRequest(
		http.MethodPost,
		"https://lifeos.example/api/v1/auth/login",
		strings.NewReader(`{"username":"secure-user","password":"correct-horse-18"}`),
	)
	loginRequest.Header.Set("Origin", "https://lifeos.example")
	handler.ServeHTTP(login, loginRequest)
	if login.Code != http.StatusOK {
		t.Fatalf("login status = %d: %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != secureSessionCookieName ||
		!cookies[0].HttpOnly || !cookies[0].Secure ||
		cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie is missing security flags: %+v", cookies)
	}

	var loginData struct {
		Data struct {
			CSRFToken string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(login.Body).Decode(&loginData); err != nil {
		t.Fatal(err)
	}
	if loginData.Data.CSRFToken == "" {
		t.Fatal("login response has no CSRF token")
	}

	for _, test := range []struct {
		name   string
		origin string
		csrf   string
	}{
		{name: "missing csrf", origin: "https://lifeos.example"},
		{name: "foreign origin", origin: "https://attacker.example", csrf: loginData.Data.CSRFToken},
		{name: "wrong csrf", origin: "https://lifeos.example", csrf: "wrong-token"},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost,
				"https://lifeos.example/api/v1/auth/logout",
				nil,
			)
			request.AddCookie(cookies[0])
			request.Header.Set("Origin", test.origin)
			request.Header.Set("X-CSRF-Token", test.csrf)
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusForbidden {
				t.Fatalf("logout status = %d, want %d", response.Code, http.StatusForbidden)
			}
		})
	}

	logout := httptest.NewRecorder()
	logoutRequest := httptest.NewRequest(
		http.MethodPost,
		"https://lifeos.example/api/v1/auth/logout",
		nil,
	)
	logoutRequest.AddCookie(cookies[0])
	logoutRequest.Header.Set("Origin", "https://lifeos.example")
	logoutRequest.Header.Set("X-CSRF-Token", loginData.Data.CSRFToken)
	handler.ServeHTTP(logout, logoutRequest)
	if logout.Code != http.StatusOK {
		t.Fatalf("valid logout status = %d: %s", logout.Code, logout.Body.String())
	}

	session := httptest.NewRecorder()
	sessionRequest := httptest.NewRequest(http.MethodGet, "https://lifeos.example/api/v1/auth/session", nil)
	sessionRequest.AddCookie(cookies[0])
	handler.ServeHTTP(session, sessionRequest)
	if session.Code != http.StatusUnauthorized {
		t.Fatalf("session after logout status = %d, want %d", session.Code, http.StatusUnauthorized)
	}
	logOutput := logs.String()
	if !strings.Contains(logOutput, "account login succeeded") {
		t.Fatalf("successful login was not logged: %s", logOutput)
	}
	for _, secret := range []string{"secure-user", "correct-horse-18", cookies[0].Value, loginData.Data.CSRFToken} {
		if strings.Contains(logOutput, secret) {
			t.Fatalf("sensitive authentication data %q leaked into logs", secret)
		}
	}
}

type testAuthStore struct {
	account  auth.Account
	hash     string
	sessions map[string]auth.SessionRecord
}

func newTestAuthStore() *testAuthStore {
	return &testAuthStore{sessions: make(map[string]auth.SessionRecord)}
}

func (s *testAuthStore) CreateInitialAccount(
	_ context.Context,
	username, normalized, passwordHash string,
) (auth.Account, error) {
	if s.account.ID != 0 {
		return auth.Account{}, auth.ErrAlreadyInitialized
	}
	s.account = auth.Account{ID: 1, Username: username}
	s.hash = passwordHash
	_ = normalized
	return s.account, nil
}

func (s *testAuthStore) CreateAccount(
	_ context.Context,
	_, _, _, _ string,
) (auth.Account, error) {
	return auth.Account{}, auth.ErrNoAccounts
}

func (s *testAuthStore) AccountByUsername(
	_ context.Context,
	normalized string,
) (auth.Account, string, error) {
	if s.account.ID == 0 || !strings.EqualFold(s.account.Username, normalized) {
		return auth.Account{}, "", auth.ErrNotFound
	}
	return s.account, s.hash, nil
}

func (s *testAuthStore) CreateSession(
	_ context.Context,
	userID int64,
	tokenHash []byte,
	csrfToken string,
	expiresAt time.Time,
) error {
	key := fmt.Sprintf("%x", tokenHash)
	s.sessions[key] = auth.SessionRecord{
		AccountID: userID,
		Username:  s.account.Username,
		CSRFToken: csrfToken,
		ExpiresAt: expiresAt,
	}
	return nil
}

func (s *testAuthStore) FindSession(_ context.Context, tokenHash []byte) (auth.SessionRecord, error) {
	record, exists := s.sessions[fmt.Sprintf("%x", tokenHash)]
	if !exists {
		return auth.SessionRecord{}, auth.ErrInvalidSession
	}
	return record, nil
}

func (s *testAuthStore) DeleteSession(_ context.Context, tokenHash []byte) error {
	delete(s.sessions, fmt.Sprintf("%x", tokenHash))
	return nil
}

var _ auth.Store = (*testAuthStore)(nil)
