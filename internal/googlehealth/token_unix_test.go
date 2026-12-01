//go:build unix

package googlehealth

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCredentialWritesPreserveExistingDirectoryPermissions(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o775); err != nil {
		t.Fatal(err)
	}

	statMode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}
	writeCredentials := func(path string) {
		t.Helper()
		if err := NewFileTokenStore(path).Save(t.Context(), &Token{AccessToken: "test"}); err != nil {
			t.Fatal(err)
		}
		if err := NewAuthSessionStore(path).Save(t.Context(), &AuthSession{State: "test", Verifier: "test"}); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{path, path + ".auth"} {
			if got := statMode(file); got != 0o600 {
				t.Errorf("%s has mode %o, want 600", file, got)
			}
		}
	}

	writeCredentials(filepath.Join(dir, "token.json"))
	if got := statMode(dir); got != 0o775 {
		t.Errorf("existing directory has mode %o, want 775", got)
	}
	privateDir := filepath.Join(dir, "private")
	writeCredentials(filepath.Join(privateDir, "token.json"))
	if got := statMode(privateDir); got != 0o700 {
		t.Errorf("new directory has mode %o, want 700", got)
	}
}
