package cli

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestDataListsPreserveSourceFamilyAcrossPages(t *testing.T) {
	for _, test := range []struct {
		operation, pathSuffix, family string
	}{
		{"list", "", "all-sources"},
		{"list", "", "google-wearables"},
		{"list", "", "google-sources"},
		{"reconcile", ":reconcile", "self-sources"},
	} {
		t.Run(test.operation+"/"+test.family, func(t *testing.T) {
			tokens := make(chan string, 2)
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				query := request.URL.Query()
				if request.Method != http.MethodGet || request.URL.Path != "/v4/users/me/dataTypes/steps/dataPoints"+test.pathSuffix ||
					query.Get("dataSourceFamily") != "users/me/dataSourceFamilies/"+test.family {
					t.Errorf("unexpected request %s %s", request.Method, request.URL)
				}
				token := query.Get("pageToken")
				select {
				case tokens <- token:
				default:
					t.Error("unexpected extra page")
				}
				if token == "" {
					_, _ = io.WriteString(writer, `{"nextPageToken":"last"}`)
					return
				}
				_, _ = io.WriteString(writer, `{"dataPoints":[]}`)
			}))
			defer server.Close()
			tokenPath := filepath.Join(t.TempDir(), "token.json")
			if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			_, stderr, code := runCLI(t, "--client-id=test", "--client-secret=test", "--api-url="+server.URL, "--token-path="+tokenPath,
				"data", test.operation, "steps", "--all-pages", "--data-source-family="+test.family)
			if code != 0 || stderr != "" || len(tokens) != 2 {
				t.Fatalf("code=%d stderr=%q pages=%d", code, stderr, len(tokens))
			}
			if first, last := <-tokens, <-tokens; first != "" || last != "last" {
				t.Errorf("page tokens = %q, %q", first, last)
			}
		})
	}
}

func TestRawDataListsRejectExplicitSourceFamilyForUnsupportedTypes(t *testing.T) {
	for _, dataType := range []string{"sleep", "food", "food-measurement-unit"} {
		stdout, stderr, code := runCLI(t, "--json", "data", "list", dataType, "--data-source-family=all-sources")
		if code != 2 || stdout != "" || !strings.Contains(stderr, `"code": "invalid_data_source_family"`) {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", dataType, code, stdout, stderr)
		}
	}
}

func TestRollupsResumeWithOriginalQuery(t *testing.T) {
	type observedRequest struct {
		path, token string
		body        map[string]json.RawMessage
	}
	requests := make(chan observedRequest, 6)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var token string
		if err := json.Unmarshal(body["pageToken"], &token); err != nil {
			t.Error(err)
		}
		delete(body, "pageToken")
		requests <- observedRequest{request.URL.Path, token, body}
		switch token {
		case "resume":
			_, _ = io.WriteString(writer, `{"rollupDataPoints":[{"first":true}],"nextPageToken":"last"}`)
		case "last":
			_, _ = io.WriteString(writer, `{"rollupDataPoints":[{"second":true}]}`)
		default:
			writer.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	tokenPath := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		operation, pathSuffix, windowField string
		flags                              []string
	}{
		{"rollup", ":rollUp", "windowSize", []string{"--start=2026-07-01T00:00:00Z", "--end=2026-07-03T00:00:00Z", "--window=15m"}},
		{"daily-rollup", ":dailyRollUp", "windowSizeDays", []string{"--start=2026-07-01", "--end=2026-07-03", "--window-days=2"}},
	} {
		t.Run(test.operation, func(t *testing.T) {
			args := []string{"--json", "--compact", "--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + tokenPath,
				"data", test.operation, "steps", "--page-size=7", "--page-token=resume", "--data-source-family=self-sources"}
			args = append(args, test.flags...)
			stdout, stderr, code := runCLI(t, args...)
			if code != 0 || stderr != "" || !strings.Contains(stdout, `"nextPageToken":"last"`) || len(requests) != 1 {
				t.Fatalf("single page: code=%d stdout=%q stderr=%q requests=%d", code, stdout, stderr, len(requests))
			}
			single := <-requests
			stdout, stderr, code = runCLI(t, append(args, "--all-pages")...)
			if code != 0 || stderr != "" || strings.TrimSpace(stdout) != `{"rollupDataPoints":[{"first":true},{"second":true}]}` || len(requests) != 2 {
				t.Fatalf("all pages: code=%d stdout=%q stderr=%q requests=%d", code, stdout, stderr, len(requests))
			}
			first, last := <-requests, <-requests
			if first.token != "resume" || last.token != "last" || single.token != first.token ||
				first.path != "/v4/users/me/dataTypes/steps/dataPoints"+test.pathSuffix || last.path != first.path || single.path != first.path ||
				!maps.EqualFunc(first.body, last.body, equalRawJSON) || !maps.EqualFunc(first.body, single.body, equalRawJSON) {
				t.Errorf("unexpected requests or changed query: %+v, %+v, %+v", single, first, last)
			}
			if string(first.body["pageSize"]) != "7" || string(first.body["dataSourceFamily"]) != `"users/me/dataSourceFamilies/self-sources"` ||
				first.body["range"] == nil || first.body[test.windowField] == nil {
				t.Errorf("missing query parameters: %s", first.body)
			}
		})
	}
}

func equalRawJSON(first, second json.RawMessage) bool {
	return string(first) == string(second)
}

func TestDeviceListStillFollowsAllPagesByDefault(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("pageToken") == "" {
			_, _ = io.WriteString(writer, `{"pairedDevices":[{"displayName":"first"}],"nextPageToken":"last"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"pairedDevices":[{"displayName":"last"}]}`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(path).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "--compact", "--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + path, "device", "list"}
	stdout, stderr, code := runCLI(t, args...)
	if code != 0 || stderr != "" || strings.TrimSpace(stdout) != `{"pairedDevices":[{"displayName":"first"},{"displayName":"last"}]}` {
		t.Errorf("default: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, append(args, "--all-pages=false")...)
	if code != 0 || stderr != "" || !strings.Contains(stdout, `"nextPageToken":"last"`) || strings.Contains(stdout, `"displayName":"last"`) {
		t.Errorf("single page: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}
