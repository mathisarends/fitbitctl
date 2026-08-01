package googlehealth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Token is the persisted subset of a Google OAuth token response.
type Token struct {
	AccessToken  string    `json:"accessToken"`
	TokenType    string    `json:"tokenType"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	Expiry       time.Time `json:"expiry"`
}

func (t *Token) Expired(now time.Time) bool {
	return t == nil || t.AccessToken == "" || !t.Expiry.After(now.Add(30*time.Second))
}

type TokenStore interface {
	Load(context.Context) (*Token, error)
	Save(context.Context, *Token) error
	Delete(context.Context) error
}

type FileTokenStore struct{ path string }

func NewFileTokenStore(path string) *FileTokenStore { return &FileTokenStore{path: path} }

func (s *FileTokenStore) Path() string { return s.path }

func (s *FileTokenStore) Load(ctx context.Context) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var token Token
	if err := json.NewDecoder(file).Decode(&token); err != nil {
		return nil, fmt.Errorf("decode token: %w", err)
	}
	return &token, nil
}

func (s *FileTokenStore) Save(ctx context.Context, token *Token) error {
	if token == nil || token.AccessToken == "" {
		return errors.New("refusing to save an empty token")
	}
	return writePrivateJSON(ctx, s.path, token)
}

func (s *FileTokenStore) Delete(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// AuthSession binds a headless code exchange to its PKCE and state values.
type AuthSession struct {
	State       string    `json:"state"`
	Verifier    string    `json:"verifier"`
	RedirectURI string    `json:"redirectUri"`
	Scopes      []string  `json:"scopes"`
	CreatedAt   time.Time `json:"createdAt"`
}

type AuthSessionStore struct{ path string }

func NewAuthSessionStore(tokenPath string) *AuthSessionStore {
	return &AuthSessionStore{path: tokenPath + ".auth"}
}

func (s *AuthSessionStore) Load(ctx context.Context) (*AuthSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var session AuthSession
	if err := json.NewDecoder(file).Decode(&session); err != nil {
		return nil, fmt.Errorf("decode auth session: %w", err)
	}
	return &session, nil
}

func (s *AuthSessionStore) Save(ctx context.Context, session *AuthSession) error {
	if session == nil || session.State == "" || session.Verifier == "" {
		return errors.New("refusing to save an empty auth session")
	}
	return writePrivateJSON(ctx, s.path, session)
}

func (s *AuthSessionStore) Delete(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writePrivateJSON(ctx context.Context, path string, value any) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create credential directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return fmt.Errorf("secure credential directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".fitbitctl-*")
	if err != nil {
		return fmt.Errorf("create temporary credential file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if err != nil {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err = temporary.Chmod(0o600); err != nil {
		return fmt.Errorf("secure credential file: %w", err)
	}
	encoder := json.NewEncoder(temporary)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(value); err != nil {
		return fmt.Errorf("encode credential file: %w", err)
	}
	if err = temporary.Sync(); err != nil {
		return fmt.Errorf("sync credential file: %w", err)
	}
	if err = temporary.Close(); err != nil {
		return fmt.Errorf("close credential file: %w", err)
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace credential file: %w", err)
	}
	return nil
}
