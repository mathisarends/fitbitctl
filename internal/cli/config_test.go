package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultEnvFileIsOptionalForAccountCommands(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("FITBITCTL_TOKEN_PATH", filepath.Join(dir, "token.json"))

	stdout, stderr, code := runCLI(t, "--json", "auth", "status")
	if code != 0 || stderr != "" || !strings.Contains(stdout, `"authenticated": false`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, args := range [][]string{
		{"--env-file", "missing.env", "auth", "status"},
		{"auth", "status", "--env-file=.env"},
	} {
		stdout, stderr, code := runCLI(t, append([]string{"--json"}, args...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, `"code": "invalid_config"`) {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
}

func TestOfflineCommandsSkipDefaultEnvFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("INVALID\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"data", "types"}, {"data", "describe", "steps"}, {"version"}} {
		stdout, stderr, code := runCLI(t, args...)
		if code != 0 || stdout == "" || stderr != "" {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, code, stdout, stderr)
		}
	}
	stdout, stderr, code := runCLI(t, "--json", "data", "describe", "steps", "--env-file=.env")
	if code != 2 || stdout != "" || !strings.Contains(stderr, `"code": "invalid_config"`) {
		t.Errorf("explicit file: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestDotenvSyntaxErrorsRedactLineContents(t *testing.T) {
	const marker = "SYNTHETIC_SECRET_MARKER"
	for _, test := range []struct{ line, diagnostic string }{
		{"FITBITCTL_CLIENT_SECRET " + marker, "expected KEY=VALUE"},
		{"=" + marker, "empty key"},
	} {
		path := filepath.Join(t.TempDir(), "synthetic.env")
		if err := os.WriteFile(path, []byte("# comment\n\n"+test.line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, flags := range [][]string{nil, {"--json"}} {
			args := append(flags, "--env-file="+path, "auth", "status")
			stdout, stderr, code := runCLI(t, args...)
			if code != 2 || stdout != "" || strings.Contains(stderr, marker) ||
				!strings.Contains(stderr, "synthetic.env:3") || !strings.Contains(stderr, test.diagnostic) {
				t.Errorf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
		}
	}
}
