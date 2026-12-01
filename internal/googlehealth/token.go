package googlehealth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// Token is the persisted subset of a Google OAuth token response.
type Token struct {
	AccessToken  string    `json:"accessToken"`
	TokenType    string    `json:"tokenType"`
	RefreshToken string    `json:"refreshToken,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	Expiry       time.Time `json:"expiry"`
	revision     string
}

type storedToken struct {
	Token
	Revision string `json:"revision"`
}

func (t *Token) Expired(now time.Time) bool {
	return t == nil || t.AccessToken == "" || !t.Expiry.After(now.Add(30*time.Second))
}

type TokenStore interface {
	Load(context.Context) (*Token, error)
	Replace(context.Context, *Token, *Token) (bool, error)
}

type FileTokenStore struct{ path string }

func NewFileTokenStore(path string) *FileTokenStore { return &FileTokenStore{path: path} }

func (s *FileTokenStore) Path() string { return s.path }

func (s *FileTokenStore) Load(ctx context.Context) (*Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := openTokenFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var token storedToken
	if err := json.NewDecoder(file).Decode(&token); err != nil {
		return nil, fmt.Errorf("decode token: %w", err)
	}
	token.Token.revision = token.Revision
	return &token.Token, nil
}

func (s *FileTokenStore) Save(ctx context.Context, token *Token) error {
	return s.withLock(ctx, true, func() error { return s.save(ctx, token) })
}

func (s *FileTokenStore) save(ctx context.Context, token *Token) error {
	if token == nil || token.AccessToken == "" {
		return errors.New("refusing to save an empty token")
	}
	revision, err := randomURLSafe(16)
	if err != nil {
		return fmt.Errorf("generate token revision: %w", err)
	}
	return writePrivateJSON(ctx, s.path, storedToken{Token: *token, Revision: revision})
}

// Replace commits a refresh only while the saved token is still the one it used.
func (s *FileTokenStore) Replace(ctx context.Context, previous, next *Token) (bool, error) {
	replaced := false
	err := s.withLock(ctx, false, func() error {
		current, err := s.Load(ctx)
		if err != nil || !sameToken(current, previous) {
			return err
		}
		if err := s.save(ctx, next); err != nil {
			return err
		}
		replaced = true
		return nil
	})
	return replaced, err
}

func sameToken(current, previous *Token) bool {
	if current == nil || previous == nil {
		return false
	}
	if current.revision != "" || previous.revision != "" {
		return current.revision == previous.revision
	}
	// Older credential files have no revision.
	return current.AccessToken == previous.AccessToken && current.RefreshToken == previous.RefreshToken &&
		current.Scope == previous.Scope && current.TokenType == previous.TokenType && current.Expiry.Equal(previous.Expiry)
}

func (s *FileTokenStore) Delete(ctx context.Context) error {
	return s.withLock(ctx, false, func() error {
		err := os.Remove(s.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	})
}

func (s *FileTokenStore) withLock(ctx context.Context, createDirectory bool, action func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if createDirectory {
		if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
			return fmt.Errorf("create credential directory: %w", err)
		}
	}
	// All processes lock the sidecar, whose identity survives replacing the token.
	lock := flock.New(s.path+".lock", flock.SetPermissions(0o600))
	locked, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if !createDirectory && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock OAuth token: %w", err)
	}
	if !locked {
		return errors.New("could not lock OAuth token")
	}
	defer func() { _ = lock.Close() }()
	if err := ctx.Err(); err != nil {
		return err
	}
	return action()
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
