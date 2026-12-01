package googlehealth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRollupPayloadUsesTheDocumentedWindowAndRange(t *testing.T) {
	requests := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests <- body
		_, _ = io.WriteString(writer, `{"rollupDataPoints":[{"futureField":{"counter":9007199254740993}}]}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
	start := time.Date(2026, 7, 1, 0, 0, 0, 123000000, time.FixedZone("test", 2*60*60))
	end := start.AddDate(0, 0, 1)
	for _, test := range []struct {
		call func() (json.RawMessage, error)
		want string
	}{
		{
			func() (json.RawMessage, error) {
				return client.Rollup(t.Context(), "steps", PhysicalRollupOptions{Start: start, End: end, Window: 1500 * time.Millisecond})
			},
			`{"pageSize":0,"windowSize":"1.500000000s","range":{"startTime":"2026-06-30T22:00:00.123Z","endTime":"2026-07-01T22:00:00.123Z"}}`,
		},
		{
			func() (json.RawMessage, error) {
				return client.DailyRollup(t.Context(), "steps", DailyRollupOptions{
					Start: start, End: end, PageSize: 5, PageToken: "continue", DataSourceFamily: AllSources,
				})
			},
			`{"pageSize":5,"pageToken":"continue","dataSourceFamily":"users/me/dataSourceFamilies/all-sources","windowSizeDays":1,
			"range":{"start":{"date":{"year":2026,"month":7,"day":1}},"end":{"date":{"year":2026,"month":7,"day":2}}}}`,
		},
	} {
		raw, err := test.call()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"futureField":{"counter":9007199254740993}`) {
			t.Errorf("unknown field changed: %s", raw)
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(test.want), &want); err != nil {
			t.Fatal(err)
		}
		if got := <-requests; !reflect.DeepEqual(got, want) {
			t.Errorf("request = %#v, want %#v", got, want)
		}
	}
}

func TestRequestsUseCanonicalDataTypeIDs(t *testing.T) {
	type observedRequest struct{ path, body string }
	requests := make(chan observedRequest, 6)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- observedRequest{request.URL.Path, string(body)}
		_, _ = io.WriteString(writer, "{}")
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	physical := PhysicalRollupOptions{Start: start, End: end, Window: time.Second}
	daily := DailyRollupOptions{Start: start, End: end}
	for _, test := range []struct {
		id, path string
		call     func(string) error
	}{
		{"sleep", "/sleep/dataPoints/id", func(id string) error { _, err := client.GetData(t.Context(), id, "id"); return err }},
		{"heart-rate", "/heart-rate/dataPoints:rollUp", func(id string) error { _, err := client.Rollup(t.Context(), id, physical); return err }},
		{"heart-rate", "/heart-rate/dataPoints:dailyRollUp", func(id string) error { _, err := client.DailyRollup(t.Context(), id, daily); return err }},
	} {
		if err := test.call(test.id); err != nil {
			t.Fatal(err)
		}
		if err := test.call(" " + strings.ToUpper(test.id) + " "); err != nil {
			t.Fatal(err)
		}
		first, second := <-requests, <-requests
		if first != second || first.path != "/v4/users/me/dataTypes"+test.path {
			t.Errorf("requests differ or use wrong path: %+v and %+v", first, second)
		}
	}
}

func TestRollupLimitsPreventInvalidRequests(t *testing.T) {
	requests := make(chan struct{}, 10)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests <- struct{}{}
		_, _ = io.WriteString(writer, "{}")
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
	start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		typeID, wantError   string
		daily               bool
		pageSize, rangeDays int
		window              time.Duration
	}{
		{"HEART-RATE", "invalid_page_size", true, 15, 1, 0},
		{"HEART-RATE", "", true, 14, 14, 0},
		{"steps", "invalid_page_size", true, 91, 1, 0},
		{"steps", "", true, 90, 90, 0},
		{"HEART-RATE", "invalid_range", true, 0, 31, 0},
		{"HEART-RATE", "invalid_range", false, 0, 31, time.Second},
		{"steps", "invalid_window", false, 0, 1, 999 * time.Millisecond},
		{"steps", "", false, 0, 1, time.Second},
	} {
		end := start.AddDate(0, 0, test.rangeDays)
		before := len(requests)
		var err error
		if test.daily {
			_, err = client.DailyRollup(t.Context(), test.typeID, DailyRollupOptions{Start: start, End: end, PageSize: test.pageSize})
		} else {
			_, err = client.Rollup(t.Context(), test.typeID, PhysicalRollupOptions{Start: start, End: end, PageSize: test.pageSize, Window: test.window})
		}
		if test.wantError == "" {
			if err != nil || len(requests) != before+1 {
				t.Errorf("%+v: err=%v requests=%d", test, err, len(requests)-before)
			}
			continue
		}
		inputErr, ok := err.(*InputError)
		if !ok || inputErr.Code != test.wantError || len(requests) != before {
			t.Errorf("%+v: err=%v requests=%d", test, err, len(requests)-before)
		}
	}
}
