package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestHistoricalRollupExportResumesAtWholeWindows(t *testing.T) {
	const day = 24 * time.Hour
	for _, test := range []struct {
		operation, id  string
		layout, window string
		start          time.Time
		span, bucket   time.Duration
		chunk          time.Duration
	}{
		{"daily-rollup", "heart-rate", time.DateOnly, "--window-days=3",
			time.Date(2025, 3, 16, 0, 0, 0, 0, time.UTC), 31 * day, 3 * day, 12 * day},
		{"rollup", "steps", time.RFC3339Nano, "--window=168h1ms",
			time.Date(2025, 1, 1, 0, 0, 0, 123000000, time.UTC), 181 * day, 7*day + time.Millisecond, 84*day + 12*time.Millisecond},
	} {
		t.Run(test.operation, func(t *testing.T) {
			dir := t.TempDir()
			tokenPath := filepath.Join(dir, "token.json")
			if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(),
				&googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			end := test.start.Add(test.span)
			secondRange := test.start.Add(test.chunk)
			thirdRange := secondRange.Add(test.chunk)
			interrupted, cancel := context.WithCancel(t.Context())
			defer cancel()
			var rejectFirstRange, interruptSecondRange atomic.Bool
			interruptSecondRange.Store(true)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				requests.Add(1)
				var body struct {
					PageToken, WindowSize, DataSourceFamily string
					PageSize, WindowSizeDays                int
					Range                                   struct {
						StartTime, EndTime time.Time
						Start, End         struct {
							Date struct {
								Year, Day int
								Month     time.Month
							}
						}
					}
				}
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Error(err)
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				start, stop := body.Range.StartTime, body.Range.EndTime
				if test.operation == "daily-rollup" {
					from, to := body.Range.Start.Date, body.Range.End.Date
					start = time.Date(from.Year, from.Month, from.Day, 0, 0, 0, 0, time.UTC)
					stop = time.Date(to.Year, to.Month, to.Day, 0, 0, 0, 0, time.UTC)
					if body.WindowSizeDays != 3 || !strings.HasSuffix(request.URL.Path, ":dailyRollUp") {
						t.Errorf("daily request: path=%s, window=%d", request.URL.Path, body.WindowSizeDays)
					}
				} else if window, err := time.ParseDuration(body.WindowSize); err != nil ||
					window != test.bucket || !strings.HasSuffix(request.URL.Path, ":rollUp") {
					t.Errorf("physical request: path=%s, window=%q", request.URL.Path, body.WindowSize)
				}
				if body.DataSourceFamily != "users/me/dataSourceFamilies/google-wearables" || body.PageSize != 2 {
					t.Errorf("family=%q page size=%d", body.DataSourceFamily, body.PageSize)
				}
				validRanges := map[time.Time]time.Time{test.start: secondRange, secondRange: thirdRange, thirdRange: end}
				expectedEnd, known := validRanges[start]
				if !known || !expectedEnd.Equal(stop) || (start.Equal(test.start) && rejectFirstRange.Load()) {
					t.Errorf("unexpected request range %s to %s", start, stop)
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				offset := 0
				if body.PageToken != "" {
					var err error
					offset, err = strconv.Atoi(body.PageToken)
					if err != nil || offset < 1 {
						t.Errorf("invalid test cursor %q", body.PageToken)
						writer.WriteHeader(http.StatusBadRequest)
						return
					}
				}
				if start.Equal(secondRange) && offset > 0 && interruptSecondRange.Load() {
					cancel()
					<-request.Context().Done()
					return
				}
				page := struct {
					Points []exportFixtureWindow `json:"rollupDataPoints"`
					Token  string                `json:"nextPageToken,omitempty"`
				}{}
				bucket := start.Add(time.Duration(offset) * test.bucket)
				for bucket.Before(stop) && len(page.Points) < body.PageSize {
					next := exportRangeEnd(bucket, stop, test.bucket)
					page.Points = append(page.Points, exportFixtureWindow{bucket, next, 9007199254740993})
					bucket = next
					offset++
				}
				if bucket.Before(stop) {
					page.Token = strconv.Itoa(offset)
				}
				if err := json.NewEncoder(writer).Encode(page); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			run := func(ctx context.Context, output string, pageSize int, extra ...string) (string, string, int) {
				args := []string{"--compact", "--json", "--client-id=test", "--client-secret=test",
					"--token-path=" + tokenPath, "--api-url=" + server.URL, "data", "export", test.operation, test.id,
					"--start=" + test.start.Format(test.layout), "--end=" + end.Format(test.layout),
					test.window, "--data-source-family=google-wearables", "--page-size=" + strconv.Itoa(pageSize), "--output=" + output}
				var stdout, stderr bytes.Buffer
				exit := Run(ctx, append(args, extra...), strings.NewReader(""), &stdout, &stderr)
				return stdout.String(), stderr.String(), exit
			}
			output := filepath.Join(dir, "interrupted")
			if stdout, stderr, exit := run(interrupted, output, 2); exit != 1 || stdout != "" || !strings.Contains(stderr, "context canceled") {
				t.Fatalf("interrupted export exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
			before, ranges := readExportFixture(t, output)
			if ranges != 1 || len(before) == 0 {
				t.Fatalf("expected one durable range, got %d: %s", ranges, before)
			}
			calls := requests.Load()
			_, stderr, exit := run(t.Context(), output, 3, "--resume")
			if exit != 2 || requests.Load() != calls {
				t.Fatalf("changed options exit=%d stderr=%q, calls=%d", exit, stderr, requests.Load()-calls)
			}
			checkCLIError(t, stderr, "invalid_export_resume", 0)
			_, stderr, exit = run(t.Context(), output, 2)
			if exit != 2 || requests.Load() != calls {
				t.Fatalf("existing export exit=%d stderr=%q, calls=%d", exit, stderr, requests.Load()-calls)
			}
			checkCLIError(t, stderr, "export_exists", 0)

			interruptSecondRange.Store(false)
			rejectFirstRange.Store(true)
			if stdout, stderr, exit := run(t.Context(), output, 2, "--resume"); exit != 0 ||
				stderr != "" || !strings.Contains(stdout, `"rangesCompleted":3`) {
				t.Fatalf("resume exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
			}
			resumed, ranges := readExportFixture(t, output)
			if ranges != 3 || !bytes.HasPrefix(resumed, before) {
				t.Fatalf("resume saved %d ranges or changed previously committed output", ranges)
			}
			calls = requests.Load()
			if _, stderr, exit := run(t.Context(), output, 2, "--resume"); exit != 0 || requests.Load() != calls {
				t.Fatalf("completed resume exit=%d stderr=%q, calls=%d", exit, stderr, requests.Load()-calls)
			}

			rejectFirstRange.Store(false)
			fullOutput := filepath.Join(dir, "uninterrupted")
			if _, stderr, exit := run(t.Context(), fullOutput, 2); exit != 0 {
				t.Fatalf("uninterrupted exit=%d stderr=%q", exit, stderr)
			}
			uninterrupted, ranges := readExportFixture(t, fullOutput)
			if ranges != 3 || !bytes.Equal(resumed, uninterrupted) {
				t.Fatal("resumed and uninterrupted exports differ")
			}
			var expected bytes.Buffer
			encoder := json.NewEncoder(&expected)
			for start := test.start; start.Before(end); {
				stop := exportRangeEnd(start, end, test.bucket)
				if err := encoder.Encode(exportFixtureWindow{start, stop, 9007199254740993}); err != nil {
					t.Fatal(err)
				}
				start = stop
			}
			if !bytes.Equal(resumed, expected.Bytes()) {
				t.Fatalf("wrong windows in resumed export: got %s, want %s", resumed, &expected)
			}
		})
	}
}

type exportFixtureWindow struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	FutureField int64     `json:"futureField"`
}

func readExportFixture(t *testing.T, dir string) ([]byte, int) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "[0-9]*.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var result []byte
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, data...)
	}
	return result, len(files)
}

func TestHistoricalRollupRejectsWindowsThatCannotBeSplit(t *testing.T) {
	for _, args := range [][]string{
		{"daily-rollup", "heart-rate", "--start=2025-01-01", "--end=2025-02-01", "--window-days=15"},
		{"rollup", "steps", "--start=2025-01-01T00:00:00Z", "--end=2025-06-01T00:00:00Z", "--window=2184h"},
	} {
		output := filepath.Join(t.TempDir(), "export")
		args = append(append([]string{"--json", "data", "export"}, args...), "--output="+output)
		stdout, stderr, exit := runCLI(t, args...)
		if exit != 2 || stdout != "" {
			t.Fatalf("%v exit=%d stdout=%q stderr=%q", args, exit, stdout, stderr)
		}
		checkCLIError(t, stderr, "invalid_window", 0)
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatalf("export target was created: stat: %v", err)
		}
	}
}
