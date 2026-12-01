package googlehealth

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigEnvironmentOverridesDotenv(t *testing.T) {
	t.Setenv("FITBITCTL_CLIENT_ID", "from-env")
	t.Setenv("FITBITCTL_CLIENT_SECRET", "")
	t.Setenv("FITBITCTL_TOKEN_PATH", filepath.Join(t.TempDir(), "token.json"))
	envFile := filepath.Join(t.TempDir(), ".env")
	contents := []byte("FITBITCTL_CLIENT_ID=from-file\nFITBITCTL_CLIENT_SECRET='secret'\nFITBITCTL_REDIRECT_URI=https://example.test/callback\n")
	if err := os.WriteFile(envFile, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if config.ClientID != "from-env" {
		t.Fatalf("ClientID = %q", config.ClientID)
	}
	if config.ClientSecret != "" {
		t.Fatalf("an explicitly empty environment value must win: %q", config.ClientSecret)
	}
	if config.RedirectURI != "https://example.test/callback" {
		t.Fatalf("RedirectURI = %q", config.RedirectURI)
	}
}

func TestReadDotenvRejectsMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("NOT_AN_ASSIGNMENT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected error")
	}
}

func TestCatalogIsUniqueAndOperationsAreKnown(t *testing.T) {
	seen := map[string]bool{}
	known := map[Operation]bool{OpList: true, OpGet: true, OpReconcile: true, OpRollup: true, OpDailyRollup: true, OpExportTCX: true}
	for _, item := range DataTypes {
		if seen[item.ID] {
			t.Fatalf("duplicate data type %q", item.ID)
		}
		seen[item.ID] = true
		if item.FilterName == "" || item.Scope == "" || item.Kind == "" {
			t.Fatalf("incomplete data type: %+v", item)
		}
		for _, operation := range item.Operations {
			if !known[operation] {
				t.Fatalf("unknown operation %q", operation)
			}
		}
	}
}
