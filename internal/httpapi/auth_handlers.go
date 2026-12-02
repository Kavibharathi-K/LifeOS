package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"lifeos/internal/auth"
	"lifeos/internal/life"
	"lifeos/web"
)

const (
	sessionCookieName       = "lifeos_session"
	secureSessionCookieName = "__Host-lifeos_session"
)

type sessionContextKey struct{}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requestSession(r); err != nil {
		if errors.Is(err, auth.ErrInvalidSession) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		s.respondError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	web.Handler().ServeHTTP(w, r)
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requestSession(r); err == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	} else if !errors.Is(err, auth.ErrInvalidSession) {
		s.respondError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.URL.Path = "/login.html"
	web.Handler().ServeHTTP(w, r)
}

func (s *Server) authSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, err := s.requestSession(r)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidSession) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": map[string]string{"code": "unauthorized", "message": "Sign in to continue."},
			})
		} else {
			s.respondError(w, err)
		}
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"account":    auth.Account{ID: session.AccountID, Username: session.Username},
		"csrf_token": session.CSRFToken,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r, s.config.SecureCookies) {
		s.logger.Warn("authentication origin rejected", "action", "login")
		writeAuthError(w, http.StatusForbidden, "invalid_origin", "Request origin was rejected.")
		return
	}
	if !s.allowAuthAttempt(w, r, "login-ip", 30, 15*time.Minute) {
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	usernameKey := "login-username:" + strings.ToLower(strings.TrimSpace(input.Username))
	if !s.allowAuthKey(w, usernameKey, 10, 15*time.Minute) {
		return
	}
	session, err := s.authService.Login(r.Context(), input.Username, input.Password)
	if err != nil {
		s.respondAuthError(w, err)
		return
	}
	s.setSessionCookie(w, session)
	s.logger.Info("account login succeeded", "account_id", session.Account.ID)
	writeData(w, http.StatusOK, map[string]any{
		"account":    session.Account,
		"csrf_token": session.CSRFToken,
	})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !sameOrigin(r, s.config.SecureCookies) {
		s.logger.Warn("authentication origin rejected", "action", "register")
		writeAuthError(w, http.StatusForbidden, "invalid_origin", "Request origin was rejected.")
		return
	}
	if !s.allowAuthAttempt(w, r, "register", 3, time.Hour) {
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Timezone string `json:"timezone"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.respondError(w, err)
		return
	}
	session, err := s.authService.Register(r.Context(), input.Username, input.Password, input.Timezone)
	if err != nil {
		s.respondAuthError(w, err)
		return
	}
	s.setSessionCookie(w, session)
	s.logger.Info("account registered", "account_id", session.Account.ID)
	writeData(w, http.StatusCreated, map[string]any{
		"account":    session.Account,
		"csrf_token": session.CSRFToken,
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(s.cookieName())
	if err == nil {
		if err := s.authService.Logout(r.Context(), cookie.Value); err != nil {
			s.respondError(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(),
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.config.SecureCookies,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	s.logMutation(r, "account logged out")
	writeData(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		session, err := s.requestSession(r)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidSession) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"error": map[string]string{"code": "unauthorized", "message": "Sign in to continue."},
				})
				return
			}
			s.respondError(w, err)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !sameOrigin(r, s.config.SecureCookies) ||
				!s.authService.VerifyCSRF(session, r.Header.Get("X-CSRF-Token")) {
				s.logger.Warn(
					"state-changing request rejected",
					"account_id", session.AccountID,
					"method", r.Method,
					"path", r.URL.Path,
					"reason", "origin_or_csrf",
				)
				writeAuthError(w, http.StatusForbidden, "csrf_rejected", "Request verification failed.")
				return
			}
		}
		ctx := life.WithAccountID(r.Context(), session.AccountID)
		ctx = context.WithValue(ctx, sessionContextKey{}, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) requestSession(r *http.Request) (auth.SessionRecord, error) {
	cookie, err := r.Cookie(s.cookieName())
	if err != nil {
		return auth.SessionRecord{}, auth.ErrInvalidSession
	}
	return s.authService.Authenticate(r.Context(), cookie.Value)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, session auth.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(),
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.config.SecureCookies,
		SameSite: http.SameSiteStrictMode,
		Expires:  session.ExpiresAt,
		MaxAge:   int(time.Until(session.ExpiresAt).Seconds()),
	})
}

func (s *Server) cookieName() string {
	if s.config.SecureCookies {
		return secureSessionCookieName
	}
	return sessionCookieName
}

func (s *Server) respondAuthError(w http.ResponseWriter, err error) {
	if errors.Is(err, auth.ErrInvalidCredentials) {
		s.logger.Warn("account login failed", "reason", "invalid_credentials")
	}
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeAuthError(w, http.StatusUnauthorized, "invalid_credentials", "Username or password is incorrect.")
	case errors.Is(err, auth.ErrInvalidInput):
		writeAuthError(w, http.StatusBadRequest, "invalid_input", "Use a 3–32 character username and a password of 8–72 bytes.")
	case errors.Is(err, auth.ErrUsernameTaken):
		writeAuthError(w, http.StatusConflict, "username_unavailable", "That username is unavailable.")
	case errors.Is(err, auth.ErrNoAccounts):
		writeAuthError(w, http.StatusServiceUnavailable, "initial_setup_required", "Initial account setup is required before sign-up.")
	case errors.Is(err, auth.ErrAlreadyInitialized):
		writeAuthError(w, http.StatusConflict, "already_initialized", "Initial account has already been created.")
	default:
		s.respondError(w, err)
	}
}

func (s *Server) allowAuthAttempt(
	w http.ResponseWriter,
	r *http.Request,
	action string,
	maxAttempts int,
	window time.Duration,
) bool {
	return s.allowAuthKey(w, action+":"+s.clientIP(r), maxAttempts, window)
}

func (s *Server) allowAuthKey(
	w http.ResponseWriter,
	key string,
	maxAttempts int,
	window time.Duration,
) bool {
	if s.limiter.allow(key, maxAttempts, window) {
		return true
	}
	s.logger.Warn("authentication request rate limited")
	w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
	writeAuthError(w, http.StatusTooManyRequests, "rate_limited", "Too many attempts. Try again later.")
	return false
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	return "unknown"
}

func sameOrigin(r *http.Request, requireHTTPS bool) bool {
	origin := r.Header.Get("Origin")
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Host, r.Host) {
		return false
	}
	if parsed.Scheme != "https" && (requireHTTPS || parsed.Scheme != "http") {
		return false
	}
	return true
}

func writeAuthError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set(
			"Content-Security-Policy",
			"default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'",
		)
		if s.config.SecureCookies {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

type authRateLimiter struct {
	mu       sync.Mutex
	attempts map[string][]time.Time
	now      func() time.Time
	requests int
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{attempts: make(map[string][]time.Time), now: time.Now}
}

func (l *authRateLimiter) allow(key string, limit int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-window)
	active := l.attempts[key][:0]
	for _, attempt := range l.attempts[key] {
		if attempt.After(cutoff) {
			active = append(active, attempt)
		}
	}
	if len(active) >= limit {
		l.attempts[key] = active
		return false
	}
	l.attempts[key] = append(active, now)
	l.requests++
	if l.requests%128 == 0 {
		for storedKey, attempts := range l.attempts {
			kept := attempts[:0]
			for _, attempt := range attempts {
				if now.Sub(attempt) < time.Hour {
					kept = append(kept, attempt)
				}
			}
			if len(kept) == 0 {
				delete(l.attempts, storedKey)
			} else {
				l.attempts[storedKey] = kept
			}
		}
	}
	if len(l.attempts) > 4096 {
		for storedKey := range l.attempts {
			if storedKey != key {
				delete(l.attempts, storedKey)
				break
			}
		}
	}
	return true
}
