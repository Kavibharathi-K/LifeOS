package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/term"

	"lifeos/internal/auth"
	"lifeos/internal/postgres"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("initial account bootstrap failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	slog.Info("initial account bootstrap started")
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL must be set")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("initial password must be entered from an interactive terminal")
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Fprint(os.Stderr, "Initial username [Kavibharathi]: ")
	username, err := reader.ReadString('\n')
	if err != nil && len(username) == 0 {
		return fmt.Errorf("read username: %w", err)
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = "Kavibharathi"
	}

	password, err := readPassword("Initial password: ")
	if err != nil {
		return err
	}
	confirmation, err := readPassword("Confirm password: ")
	if err != nil {
		return err
	}
	if password != confirmation {
		return errors.New("passwords did not match")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open PostgreSQL connection: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	authService, err := auth.NewService(postgres.NewRepository(db))
	if err != nil {
		return err
	}
	if err := authService.Bootstrap(ctx, username, password); err != nil {
		return fmt.Errorf("create initial account: %w", err)
	}
	slog.Info("initial account created")
	fmt.Fprintln(os.Stderr, "Initial account created. You can now sign in and enable public sign-up.")
	return nil
}

func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password securely: %w", err)
	}
	return string(password), nil
}
