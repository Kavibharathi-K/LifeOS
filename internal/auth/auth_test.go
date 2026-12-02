package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestLoginSessionAndCSRF(t *testing.T) {
	store := newMemoryStore()
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Bootstrap(context.Background(), "Kavibharathi", "correct-horse-18"); err != nil {
		t.Fatal(err)
	}

	session, err := service.Login(context.Background(), "kavibharathi", "correct-horse-18")
	if err != nil {
		t.Fatal(err)
	}
	if session.Account.Username != "Kavibharathi" || session.Token == "" || session.CSRFToken == "" {
		t.Fatalf("login session = %+v", session)
	}
	if len(store.sessions) != 1 {
		t.Fatalf("stored sessions = %d, want 1", len(store.sessions))
	}
	for tokenHash := range store.sessions {
		if tokenHash == session.Token {
			t.Fatal("raw session token was stored instead of its hash")
		}
	}

	record, err := service.Authenticate(context.Background(), session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if record.AccountID != session.Account.ID || !service.VerifyCSRF(record, session.CSRFToken) {
		t.Fatalf("authenticated session = %+v", record)
	}
	if service.VerifyCSRF(record, session.CSRFToken+"x") {
		t.Fatal("incorrect CSRF token was accepted")
	}
	if err := service.Logout(context.Background(), session.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(context.Background(), session.Token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("authentication after logout error = %v, want invalid session", err)
	}
}

func TestRegistrationAndCredentialValidation(t *testing.T) {
	store := newMemoryStore()
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Register(context.Background(), "new-user", "correct-horse-18", "Asia/Kolkata"); !errors.Is(err, ErrNoAccounts) {
		t.Fatalf("registration before bootstrap error = %v, want ErrNoAccounts", err)
	}
	if err := service.Bootstrap(context.Background(), "Kavibharathi", "correct-horse-18"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Register(context.Background(), "short", "tiny", "Asia/Kolkata"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("short password error = %v, want ErrInvalidInput", err)
	}
	if _, err := service.Register(context.Background(), "bad username", "correct-horse-18", "Asia/Kolkata"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid username error = %v, want ErrInvalidInput", err)
	}

	session, err := service.Register(context.Background(), "New_User", "correct-horse-18", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	if session.Account.Username != "New_User" {
		t.Fatalf("registered username = %q", session.Account.Username)
	}
	if _, err := service.Register(context.Background(), "new_user", "correct-horse-18", "Asia/Kolkata"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate normalized username error = %v, want ErrUsernameTaken", err)
	}
}

func TestLoginFailureIsGenericAndSessionsExpire(t *testing.T) {
	store := newMemoryStore()
	service, err := NewService(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Bootstrap(context.Background(), "some-user", "correct-horse-18"); err != nil {
		t.Fatal(err)
	}
	for _, credentials := range [][2]string{
		{"some-user", "wrong-password"},
		{"missing-user", "wrong-password"},
	} {
		if _, err := service.Login(context.Background(), credentials[0], credentials[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("login error = %v, want generic invalid credentials", err)
		}
	}

	session, err := service.Login(context.Background(), "some-user", "correct-horse-18")
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return session.ExpiresAt.Add(time.Second) }
	if _, err := service.Authenticate(context.Background(), session.Token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expired session error = %v, want ErrInvalidSession", err)
	}
}

type memoryStore struct {
	accounts map[string]Account
	hashes   map[string]string
	sessions map[string]SessionRecord
	nextID   int64
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		accounts: make(map[string]Account),
		hashes:   make(map[string]string),
		sessions: make(map[string]SessionRecord),
		nextID:   1,
	}
}

func (s *memoryStore) CreateInitialAccount(
	_ context.Context,
	username, normalized, passwordHash string,
) (Account, error) {
	if len(s.accounts) != 0 {
		return Account{}, ErrAlreadyInitialized
	}
	return s.addAccount(username, normalized, passwordHash)
}

func (s *memoryStore) CreateAccount(
	_ context.Context,
	username, normalized, passwordHash, _ string,
) (Account, error) {
	if len(s.accounts) == 0 {
		return Account{}, ErrNoAccounts
	}
	return s.addAccount(username, normalized, passwordHash)
}

func (s *memoryStore) addAccount(username, normalized, passwordHash string) (Account, error) {
	if _, exists := s.accounts[normalized]; exists {
		return Account{}, ErrUsernameTaken
	}
	account := Account{ID: s.nextID, Username: username}
	s.nextID++
	s.accounts[normalized] = account
	s.hashes[normalized] = passwordHash
	return account, nil
}

func (s *memoryStore) AccountByUsername(_ context.Context, normalized string) (Account, string, error) {
	account, exists := s.accounts[normalized]
	if !exists {
		return Account{}, "", ErrNotFound
	}
	return account, s.hashes[normalized], nil
}

func (s *memoryStore) CreateSession(
	_ context.Context,
	userID int64,
	tokenHash []byte,
	csrfToken string,
	expiresAt time.Time,
) error {
	key := fmt.Sprintf("%x", tokenHash)
	s.sessions[key] = SessionRecord{
		AccountID: userID,
		Username:  "test-user",
		CSRFToken: csrfToken,
		ExpiresAt: expiresAt,
	}
	return nil
}

func (s *memoryStore) FindSession(_ context.Context, tokenHash []byte) (SessionRecord, error) {
	session, exists := s.sessions[fmt.Sprintf("%x", tokenHash)]
	if !exists {
		return SessionRecord{}, ErrInvalidSession
	}
	return session, nil
}

func (s *memoryStore) DeleteSession(_ context.Context, tokenHash []byte) error {
	delete(s.sessions, fmt.Sprintf("%x", tokenHash))
	return nil
}
