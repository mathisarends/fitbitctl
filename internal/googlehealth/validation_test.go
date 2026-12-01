package googlehealth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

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
	options := RollupOptions{Start: start, End: start.Add(24 * time.Hour), Window: time.Second}
	for _, test := range []struct {
		id, path string
		call     func(string) error
	}{
		{"sleep", "/sleep/dataPoints/id", func(id string) error { _, err := client.GetData(t.Context(), id, "id"); return err }},
		{"heart-rate", "/heart-rate/dataPoints:rollUp", func(id string) error { _, err := client.Rollup(t.Context(), id, options); return err }},
		{"heart-rate", "/heart-rate/dataPoints:dailyRollUp", func(id string) error { _, err := client.DailyRollup(t.Context(), id, options); return err }},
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
		options := RollupOptions{Start: start, End: start.AddDate(0, 0, test.rangeDays), PageSize: test.pageSize, Window: test.window}
		call := client.Rollup
		if test.daily {
			call = client.DailyRollup
		}
		before := len(requests)
		_, err := call(t.Context(), test.typeID, options)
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
