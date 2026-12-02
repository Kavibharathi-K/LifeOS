package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrInvalidInput       = errors.New("invalid authentication input")
	ErrUsernameTaken      = errors.New("username is unavailable")
	ErrNoAccounts         = errors.New("initial account has not been created")
	ErrAlreadyInitialized = errors.New("initial account already exists")
	ErrInvalidSession     = errors.New("session is invalid or expired")
	ErrNotFound           = errors.New("account not found")
)

const (
	SessionLifetime = 7 * 24 * time.Hour
	minPasswordSize = 8
	maxPasswordSize = 72
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)

type Account struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type Session struct {
	Token     string
	CSRFToken string
	Account   Account
	ExpiresAt time.Time
}

type SessionRecord struct {
	AccountID int64
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

type Store interface {
	CreateInitialAccount(context.Context, string, string, string) (Account, error)
	CreateAccount(context.Context, string, string, string, string) (Account, error)
	AccountByUsername(context.Context, string) (Account, string, error)
	CreateSession(context.Context, int64, []byte, string, time.Time) error
	FindSession(context.Context, []byte) (SessionRecord, error)
	DeleteSession(context.Context, []byte) error
}

type Service struct {
	store     Store
	dummyHash []byte
	now       func() time.Time
}

func NewService(store Store) (*Service, error) {
	dummyHash, err := bcrypt.GenerateFromPassword([]byte("not-a-real-lifeos-password"), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("initialize password verifier: %w", err)
	}
	return &Service{store: store, dummyHash: dummyHash, now: time.Now}, nil
}

func (s *Service) Bootstrap(ctx context.Context, username, password string) error {
	accountName, normalizedName, err := validateCredentials(username, password)
	if err != nil {
		return err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash initial account password: %w", err)
	}
	_, err = s.store.CreateInitialAccount(ctx, accountName, normalizedName, string(passwordHash))
	return err
}

func (s *Service) Register(ctx context.Context, username, password, timezone string) (Session, error) {
	accountName, normalizedName, err := validateCredentials(username, password)
	if err != nil {
		return Session{}, err
	}
	if timezone == "" {
		timezone = "Asia/Kolkata"
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return Session{}, fmt.Errorf("%w: timezone is not recognized", ErrInvalidInput)
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return Session{}, fmt.Errorf("hash account password: %w", err)
	}
	account, err := s.store.CreateAccount(ctx, accountName, normalizedName, string(passwordHash), timezone)
	if err != nil {
		return Session{}, err
	}
	return s.createSession(ctx, account)
}

func (s *Service) Login(ctx context.Context, username, password string) (Session, error) {
	normalizedName := normalizeUsername(username)
	account, passwordHash, err := s.store.AccountByUsername(ctx, normalizedName)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return Session{}, err
		}
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return Session{}, ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) != nil {
		return Session{}, ErrInvalidCredentials
	}
	return s.createSession(ctx, account)
}

func (s *Service) Authenticate(ctx context.Context, token string) (SessionRecord, error) {
	tokenHash, err := decodeToken(token)
	if err != nil {
		return SessionRecord{}, ErrInvalidSession
	}
	session, err := s.store.FindSession(ctx, tokenHash)
	if errors.Is(err, ErrInvalidSession) || (!session.ExpiresAt.After(s.now()) && err == nil) {
		return SessionRecord{}, ErrInvalidSession
	}
	if err != nil {
		return SessionRecord{}, err
	}
	return session, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	tokenHash, err := decodeToken(token)
	if err != nil {
		return nil
	}
	return s.store.DeleteSession(ctx, tokenHash)
}

func (s *Service) VerifyCSRF(session SessionRecord, token string) bool {
	if token == "" || len(session.CSRFToken) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(session.CSRFToken), []byte(token)) == 1
}

func (s *Service) createSession(ctx context.Context, account Account) (Session, error) {
	token, tokenHash, err := randomToken()
	if err != nil {
		return Session{}, fmt.Errorf("create session token: %w", err)
	}
	csrfToken, _, err := randomToken()
	if err != nil {
		return Session{}, fmt.Errorf("create CSRF token: %w", err)
	}
	expiresAt := s.now().Add(SessionLifetime)
	if err := s.store.CreateSession(ctx, account.ID, tokenHash, csrfToken, expiresAt); err != nil {
		return Session{}, err
	}
	return Session{
		Token:     token,
		CSRFToken: csrfToken,
		Account:   account,
		ExpiresAt: expiresAt,
	}, nil
}

func validateCredentials(username, password string) (string, string, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) || !utf8.ValidString(password) ||
		len([]byte(password)) < minPasswordSize || len([]byte(password)) > maxPasswordSize {
		return "", "", ErrInvalidInput
	}
	return username, normalizeUsername(username), nil
}

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func randomToken() (string, []byte, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", nil, err
	}
	hash := sha256.Sum256(value)
	return base64.RawURLEncoding.EncodeToString(value), hash[:], nil
}

func decodeToken(token string) ([]byte, error) {
	if len(token) != 43 {
		return nil, ErrInvalidSession
	}
	value, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(value) != 32 {
		return nil, ErrInvalidSession
	}
	hash := sha256.Sum256(value)
	return hash[:], nil
}
