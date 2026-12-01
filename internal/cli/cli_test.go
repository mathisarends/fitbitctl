package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestNoArgumentsShowsHelp(t *testing.T) {
	stdout, stderr, code := runCLI(t)
	if code != 0 || !strings.Contains(stdout, "Usage: fitbitctl") || stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestDataTypesJSONAndFieldsNeedNoCredentials(t *testing.T) {
	stdout, stderr, code := runCLI(t, "--json", "--compact", "--fields=id,kind", "data", "types")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	var result []map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	if len(result) < 30 || len(result[0]) != 2 || result[0]["id"] == nil {
		t.Fatalf("unexpected result: %#v", result[:1])
	}
}

func TestDataListBuildsFilterAndKeepsStdoutClean(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v4/users/me/dataTypes/steps/dataPoints" {
			t.Errorf("path = %q", request.URL.Path)
		}
		if request.URL.Query().Has("dataSourceFamily") {
			t.Errorf("unexpected source family in query %q", request.URL.RawQuery)
		}
		if request.URL.Query().Get("filter") != `steps.interval.start_time >= "2026-08-01T00:00:00Z" AND steps.interval.start_time < "2026-08-02T00:00:00Z"` {
			t.Errorf("filter = %q", request.URL.Query().Get("filter"))
		}
		_, _ = io.WriteString(writer, `{"dataPoints":[{"steps":{"count":"42"}}]}`)
	}))
	defer server.Close()
	tokenPath := filepath.Join(t.TempDir(), "token.json")
	store := googlehealth.NewFileTokenStore(tokenPath)
	if err := store.Save(context.Background(), &googlehealth.Token{AccessToken: "access", RefreshToken: "refresh", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t,
		"--json", "--compact", "--client-id=client", "--client-secret=secret",
		"--api-url="+server.URL, "--token-path="+tokenPath,
		"data", "list", "steps", "--start=2026-08-01", "--end=2026-08-02",
	)
	if code != 0 || stderr != "" || !strings.Contains(stdout, `"count":"42"`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestAccountCommandsUseCanonicalPaths(t *testing.T) {
	help, stderr, code := runCLI(t, "account", "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("help: code=%d stderr=%q", code, stderr)
	}
	requests := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case requests <- request.Method + " " + request.URL.Path:
		default:
			t.Error("unexpected extra request")
		}
		_, _ = io.WriteString(writer, `{"name":"test","keep":true}`)
	}))
	defer server.Close()
	tokenPath := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ command, endpoint string }{
		{"identity", "identity"}, {"profile", "profile"}, {"settings", "settings"}, {"irn-profile", "irnProfile"},
	} {
		t.Run(test.command, func(t *testing.T) {
			if !strings.Contains(help, test.command) {
				t.Errorf("account help omits %s", test.command)
			}
			stdout, stderr, code := runCLI(t, "--json", test.command)
			if code != 2 || stdout != "" || !strings.Contains(stderr, `"code": "usage"`) {
				t.Errorf("former path: code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			stdout, stderr, code = runCLI(t, "--client-id=test", "--client-secret=test", "--api-url="+server.URL,
				"--token-path="+tokenPath, "account", test.command, "--fields=keep", "--compact")
			if code != 0 || stderr != "" || strings.TrimSpace(stdout) != `{"keep":true}` || len(requests) != 1 {
				t.Fatalf("code=%d stdout=%q stderr=%q requests=%d", code, stdout, stderr, len(requests))
			}
			if request := <-requests; request != "GET /v4/users/me/"+test.endpoint {
				t.Errorf("request = %q", request)
			}
		})
	}
}

func TestJSONConfigurationError(t *testing.T) {
	t.Setenv("FITBITCTL_CLIENT_ID", "")
	t.Setenv("FITBITCTL_CLIENT_SECRET", "")
	stdout, stderr, code := runCLI(t, "--json", "account", "identity")
	if code != 2 || stdout != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil || envelope.Error.Code != "missing_config" {
		t.Fatalf("error=%#v decode=%v", envelope, err)
	}
}

func TestAuthURLCreatesHeadlessPKCESession(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "token.json")
	stdout, stderr, code := runCLI(t, "--json", "--compact", "--client-id=client", "--token-path="+tokenPath, "auth", "url", "--scopes=activity,sleep")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	var result struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(result.URL)
	if err != nil || parsed.Query().Get("code_challenge") == "" || parsed.Query().Get("access_type") != "offline" {
		t.Fatalf("url=%q err=%v", result.URL, err)
	}
	session, err := googlehealth.NewAuthSessionStore(tokenPath).Load(context.Background())
	if err != nil || session == nil || len(session.Scopes) != 2 {
		t.Fatalf("session=%#v err=%v", session, err)
	}
}

func TestProjectRejectsUnknownFields(t *testing.T) {
	_, err := project(map[string]any{"known": true}, "missing")
	if err == nil || !strings.Contains(err.Error(), "valid: known") {
		t.Fatalf("err = %v", err)
	}
}

func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}
