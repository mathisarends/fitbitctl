package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestDataCommandsSendFractionalPhysicalBounds(t *testing.T) {
	const start = "2026-07-01T00:00:00.123Z"
	const end = "2026-07-01T00:00:00.789Z"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		switch request.Method {
		case http.MethodGet:
			want := `steps.interval.start_time >= "` + start + `" AND steps.interval.start_time < "` + end + `"`
			if got := request.URL.Query().Get("filter"); got != want {
				t.Errorf("filter = %q, want %q", got, want)
			}
		case http.MethodPost:
			var body struct {
				Range struct{ StartTime, EndTime string }
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil ||
				body.Range.StartTime != start || body.Range.EndTime != end {
				t.Errorf("rollup range = %+v, err=%v", body.Range, err)
			}
		}
		_, _ = io.WriteString(writer, "{}")
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "token.json")
	if err := googlehealth.NewFileTokenStore(path).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, string, int) {
		t.Helper()
		return runCLI(t, append([]string{"--json", "--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + path, "data"}, args...)...)
	}
	for _, operation := range []string{"list", "rollup"} {
		_, stderr, code := run(operation, "steps", "--start="+start, "--end="+end)
		if code != 0 || stderr != "" {
			t.Errorf("%s: code=%d stderr=%q", operation, code, stderr)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("got %d requests, want 2", calls.Load())
	}
	for _, test := range []struct{ id, start, end string }{
		{"steps", end, start},
		{"steps", start, "2026-07-01T02:00:00.123+02:00"},
		{"exercise", "2026-07-01T08:00:00+02:00", "2026-07-01T07:00:00Z"},
		{"exercise", "2026-07-01", "2026-07-01T00:00:00.9+02:00"},
		{"daily-resting-heart-rate", "2026-07-01", "2026-07-01T23:59:00Z"},
	} {
		stdout, stderr, code := run("list", test.id, "--start="+test.start, "--end="+test.end)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "invalid_filter") {
			t.Errorf("%+v: code=%d stdout=%q stderr=%q", test, code, stdout, stderr)
		}
	}
	if calls.Load() != 2 {
		t.Errorf("invalid ranges caused %d requests", calls.Load()-2)
	}
}
