package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestDataArgumentsAreValidatedWithoutCredentials(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FITBITCTL_CLIENT_ID", "")
	t.Setenv("FITBITCTL_CLIENT_SECRET", "")
	t.Setenv("FITBITCTL_TOKEN_PATH", filepath.Join(t.TempDir(), "token.json"))
	for _, test := range []struct {
		args []string
		code string
	}{
		{[]string{"list", "xyz"}, "unknown_data_type"},
		{[]string{"get", "xyz", "id"}, "unknown_data_type"},
		{[]string{"get", "steps", "id"}, "unsupported_operation"},
		{[]string{"get", "sleep", ""}, "invalid_id"},
		{[]string{"list", "sleep", "--page-size=26"}, "invalid_page_size"},
		{[]string{"reconcile", "steps", "--page-size=-1"}, "invalid_page_size"},
		{[]string{"rollup", "xyz", "--start=2026-07-01T00:00:00Z", "--end=2026-07-02T00:00:00Z"}, "unknown_data_type"},
		{[]string{"rollup", "steps", "--start=2026-07-01T00:00:00Z", "--end=2026-07-02T00:00:00Z", "--window=-1s"}, "invalid_window"},
		{[]string{"daily-rollup", "sleep", "--start=2026-07-01", "--end=2026-07-02"}, "unsupported_operation"},
		{[]string{"daily-rollup", "heart-rate", "--start=2026-07-01", "--end=2026-07-16"}, "invalid_range"},
	} {
		stdout, stderr, exit := runCLI(t, append([]string{"--json", "data"}, test.args...)...)
		if exit != 2 || stdout != "" {
			t.Errorf("%v: exit=%d stdout=%q stderr=%q", test.args, exit, stdout, stderr)
		}
		checkCLIError(t, stderr, test.code, 0)
	}
}

func TestExplicitAndAutomaticRefreshUseTheSameErrorClasses(t *testing.T) {
	t.Chdir(t.TempDir())
	originalClient := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = originalClient })
	path := filepath.Join(t.TempDir(), "token.json")
	store := googlehealth.NewFileTokenStore(path)
	for _, test := range []struct {
		name, body   string
		status, exit int
	}{
		{"rejected", `{"error":"invalid_grant","error_description":"refresh token expired"}`, 400, 3},
		{"transport", "", 0, 1},
		{"upstream", `{"error":"temporarily_unavailable"}`, 503, 1},
	} {
		for _, mode := range []string{"explicit", "expired", "unauthorized"} {
			t.Run(test.name+"/"+mode, func(t *testing.T) {
				expiry := time.Now().Add(time.Hour)
				if mode == "expired" {
					expiry = time.Now().Add(-time.Hour)
				}
				if err := store.Save(t.Context(), &googlehealth.Token{AccessToken: "test", RefreshToken: "test", Expiry: expiry}); err != nil {
					t.Fatal(err)
				}
				tokenCalls := 0
				http.DefaultClient = &http.Client{Transport: errorTestTransport(func(request *http.Request) (*http.Response, error) {
					if request.URL.Host == "health.googleapis.com" && mode == "unauthorized" {
						return &http.Response{StatusCode: 401, Body: io.NopCloser(strings.NewReader("{}"))}, nil
					}
					if request.URL.String() != googlehealth.TokenEndpoint {
						t.Errorf("unexpected request to %s", request.URL.Host)
						return nil, errors.New("unexpected request")
					}
					tokenCalls++
					if test.status == 0 {
						return nil, errors.New("mock connection failure")
					}
					return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.body))}, nil
				})}
				args := []string{"--json", "--client-id=test", "--client-secret=test", "--token-path=" + path}
				if mode == "explicit" {
					args = append(args, "auth", "refresh")
				} else {
					args = append(args, "account", "identity")
				}
				stdout, stderr, exit := runCLI(t, args...)
				if exit != test.exit || stdout != "" || tokenCalls != 1 {
					t.Errorf("exit=%d stdout=%q stderr=%q token calls=%d", exit, stdout, stderr, tokenCalls)
				}
				checkCLIError(t, stderr, "refresh_failed", test.status)
			})
		}
	}
}

func checkCLIError(t *testing.T, stderr, code string, status int) {
	t.Helper()
	var envelope struct {
		Error struct {
			Code   string
			Status int
		}
	}
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil ||
		envelope.Error.Code != code || envelope.Error.Status != status {
		t.Errorf("want %s with status %d, got %q (decode error=%v)", code, status, stderr, err)
	}
}

type errorTestTransport func(*http.Request) (*http.Response, error)

func (transport errorTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}
