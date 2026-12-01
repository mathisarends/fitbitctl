package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestDataListOutputPreservesNumbersAndProjectsOptionalPageFields(t *testing.T) {
	const points = `[{"steps":{"count":"9007199254740993","countNumeric":9007199254740993}}]`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Query().Get("pageToken") {
		case "last":
			_, _ = io.WriteString(writer, `{"dataPoints":`+points+`}`)
		case "empty":
			_, _ = io.WriteString(writer, "{}")
		default:
			_, _ = io.WriteString(writer, `{"dataPoints":`+points+`,"nextPageToken":"last"}`)
		}
	}))
	defer server.Close()
	tokenPath := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	run := func(flags ...string) (string, string, int) {
		t.Helper()
		return runCLI(t, append([]string{"--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + tokenPath, "data", "list", "steps"}, flags...)...)
	}
	for _, flags := range [][]string{{"--json"}, {"--json", "--compact"}, {"--fields=dataPoints"}} {
		stdout, stderr, code := run(flags...)
		var result struct{ DataPoints json.RawMessage }
		var compact bytes.Buffer
		err := json.Unmarshal([]byte(stdout), &result)
		if err == nil {
			err = json.Compact(&compact, result.DataPoints)
		}
		if code != 0 || stderr != "" || err != nil || compact.String() != points {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", flags, code, stdout, stderr)
		}
	}
	for _, test := range []struct{ token, want string }{
		{"", `{"dataPoints":` + points + `,"nextPageToken":"last"}`},
		{"last", `{"dataPoints":` + points + `,"nextPageToken":null}`},
		{"empty", `{"dataPoints":null,"nextPageToken":null}`},
	} {
		stdout, stderr, code := run("--compact", "--fields=dataPoints,nextPageToken", "--page-token="+test.token)
		if code != 0 || stderr != "" || strings.TrimSpace(stdout) != test.want {
			t.Errorf("page %q: code=%d stdout=%q stderr=%q", test.token, code, stdout, stderr)
		}
	}
	stdout, stderr, code := run("--fields=nextPageTokne", "--page-token=empty")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "invalid_fields") || !strings.Contains(stderr, "valid: dataPoints, nextPageToken") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestResourceProjectionIncludesOmittedFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.Contains(request.URL.Path, "/pairedDevices/") {
			_, _ = io.WriteString(writer, `{"name":"users/me/pairedDevices/1","deviceType":"TRACKER"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"name":"resource","newField":123}`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(path).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	args := []string{"--compact", "--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + path}
	for _, test := range []struct {
		command []string
		fields  string
		want    string
	}{
		{[]string{"device", "get", "1"}, "batteryLevel", `{"batteryLevel":null}`},
		{[]string{"device", "get", "1"}, "batteryLevel,deviceType", `{"batteryLevel":null,"deviceType":"TRACKER"}`},
		{[]string{"account", "identity"}, "legacyUserId,newField", `{"legacyUserId":null,"newField":123}`},
		{[]string{"account", "profile"}, "membershipStartDate", `{"membershipStartDate":null}`},
		{[]string{"account", "settings"}, "timeZone", `{"timeZone":null}`},
		{[]string{"account", "irn-profile"}, "enrollmentStatus", `{"enrollmentStatus":null}`},
		{[]string{"data", "get", "food-measurement-unit", "1"}, "dataSource,foodMeasurementUnit", `{"dataSource":null,"foodMeasurementUnit":null}`},
	} {
		output, stderr, exit := runCLI(t, append(append(args, "--fields="+test.fields), test.command...)...)
		if exit != 0 || stderr != "" || strings.TrimSpace(output) != test.want {
			t.Errorf("%v: exit=%d stdout=%q stderr=%q, want %s", test.command, exit, output, stderr, test.want)
		}
	}
	out, stderr, exit := runCLI(t, append(args, "device", "get", "1", "--fields=batteryLeevl")...)
	if exit != 2 || out != "" {
		t.Fatalf("misspelling exit=%d stdout=%q stderr=%q", exit, out, stderr)
	}
	checkCLIError(t, stderr, "invalid_fields", 0)
}

func TestMalformedRollupResponseIsAnUpstreamFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct{ PageToken string }
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.PageToken == "valid" {
			_, _ = io.WriteString(writer, `{"rollupDataPoints":[]}`)
			return
		}
		_, _ = io.WriteString(writer, `{"rollupDataPoints":[`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(path).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	args := []string{"--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + path, "data"}
	for _, command := range [][]string{
		{"rollup", "steps", "--start=2026-07-01T00:00:00Z", "--end=2026-07-02T00:00:00Z"},
		{"daily-rollup", "steps", "--start=2026-07-01", "--end=2026-07-02"},
	} {
		flags := append(args, command...)
		for _, mode := range [][]string{nil, {"--json"}, {"--fields=rollupDataPoints"}, {"--all-pages", "--json"}} {
			out, stderr, exit := runCLI(t, append(flags, mode...)...)
			if exit != 1 || out != "" || !strings.Contains(stderr, "API returned invalid JSON") {
				t.Errorf("%v %v: exit=%d stdout=%q stderr=%q", command, mode, exit, out, stderr)
			}
			if len(mode) > 0 {
				checkCLIError(t, stderr, "runtime_error", 0)
			}
		}
		out, stderr, exit := runCLI(t, append(flags, "--page-token=valid", "--fields=unknown")...)
		if exit != 2 || out != "" {
			t.Errorf("%v: exit=%d stdout=%q stderr=%q", command, exit, out, stderr)
		}
		checkCLIError(t, stderr, "invalid_fields", 0)
	}
}

func TestInvalidAuthProjectionPreservesCredentialsAndSendsNoRequest(t *testing.T) {
	const token = `{"accessToken":"original","refreshToken":"original","expiry":"2020-01-01T00:00:00Z"}`
	session, err := googlehealth.NewAuthSession("http://localhost:8089/callback", []string{googlehealth.ScopeHealth}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "token.json")
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := googlehealth.NewAuthSessionStore(path).Save(t.Context(), session); err != nil {
		t.Fatal(err)
	}
	sessionBytes, err := os.ReadFile(path + ".auth")
	if err != nil {
		t.Fatal(err)
	}

	originalClient := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = originalClient })
	calls := 0
	http.DefaultClient = &http.Client{Transport: projectionTestTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected token request")
	})}
	for _, command := range []string{"url", "login", "refresh", "logout"} {
		args := []string{"--fields=typo", "--client-id=test", "--client-secret=test", "--token-path=" + path, "auth", command}
		if command == "login" {
			args = append(args, "--code=test")
		}
		stdout, stderr, code := runCLI(t, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "invalid_fields") {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", command, code, stdout, stderr)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != token {
			t.Errorf("%s changed the token, read error=%v", command, err)
		}
		if got, err := os.ReadFile(path + ".auth"); err != nil || !bytes.Equal(got, sessionBytes) {
			t.Errorf("%s changed the pending session, read error=%v", command, err)
		}
	}
	if calls != 0 {
		t.Fatalf("made %d token requests", calls)
	}
}

type projectionTestTransport func(*http.Request) (*http.Response, error)

func (transport projectionTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}
