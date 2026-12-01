package googlehealth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildTimeFilter(t *testing.T) {
	cases := []struct {
		id, start, end, want string
	}{
		{"steps", "2026-08-01", "2026-08-02", `steps.interval.start_time >= "2026-08-01T00:00:00Z" AND steps.interval.start_time < "2026-08-02T00:00:00Z"`},
		{"weight", "2026-08-01T01:00:00+02:00", "", `weight.sample_time.physical_time >= "2026-07-31T23:00:00Z"`},
		{"sleep", "2026-08-01", "2026-08-02", `sleep.interval.end_time >= "2026-08-01T00:00:00Z" AND sleep.interval.end_time < "2026-08-02T00:00:00Z"`},
		{"exercise", "2026-08-01T08:00:00+02:00", "2026-08-02T08:00:00+02:00", `exercise.interval.civil_start_time >= "2026-08-01T08:00:00" AND exercise.interval.civil_start_time < "2026-08-02T08:00:00"`},
		{"daily-resting-heart-rate", "2026-08-01", "2026-08-02", `daily_resting_heart_rate.date >= "2026-08-01" AND daily_resting_heart_rate.date < "2026-08-02"`},
	}
	for _, test := range cases {
		dataType, _ := FindDataType(test.id)
		got, err := BuildTimeFilter(dataType, test.start, test.end)
		if err != nil || got != test.want {
			t.Errorf("%s: got %q err=%v, want %q", test.id, got, err, test.want)
		}
	}
}

func TestReconcileSetsWearableDataSourceFamily(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("dataSourceFamily") != "users/me/dataSourceFamilies/google-wearables" {
			t.Errorf("dataSourceFamily = %q", request.URL.Query().Get("dataSourceFamily"))
		}
		_, _ = io.WriteString(writer, `{"dataPoints":[]}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	_, err := client.ListData(context.Background(), "steps", OpReconcile, ListOptions{DataSourceFamily: GoogleWearables})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListDataPaginatesAndSendsBearer(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		if request.Header.Get("Authorization") != "Bearer access" {
			t.Errorf("authorization = %q", request.Header.Get("Authorization"))
		}
		if request.URL.Query().Get("filter") == "" {
			t.Error("filter missing")
		}
		writer.Header().Set("Content-Type", "application/json")
		if request.URL.Query().Get("pageToken") == "" {
			_, _ = io.WriteString(writer, `{"dataPoints":[{"steps":{"count":"1"}}],"nextPageToken":"next"}`)
			return
		}
		_, _ = io.WriteString(writer, `{"dataPoints":[{"steps":{"count":"2"}}]}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	result, err := client.ListData(context.Background(), "steps", "list", ListOptions{Filter: "steps.interval.start_time >= x", AllPages: true})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		DataPoints []json.RawMessage `json:"dataPoints"`
	}
	if err := json.Unmarshal(result, &decoded); err != nil || len(decoded.DataPoints) != 2 || calls != 2 {
		t.Fatalf("result=%s calls=%d err=%v", result, calls, err)
	}
}

func TestRequestRetriesRateLimit(t *testing.T) {
	var calls, sleeps int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			writer.Header().Set("Retry-After", "0")
			writer.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(writer, `{}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	client.Sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
	if _, err := client.Identity(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || sleeps != 1 {
		t.Fatalf("calls=%d sleeps=%d", calls, sleeps)
	}
}

func TestRequestRefreshesAfterUnauthorized(t *testing.T) {
	var apiCalls int
	api := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		apiCalls++
		if request.Header.Get("Authorization") == "Bearer old" {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(writer, `{"name":"users/me/identity"}`)
	}))
	defer api.Close()
	oauthServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, `{"access_token":"new","expires_in":3600}`)
	}))
	defer oauthServer.Close()
	client := testClient(t, api.URL, &Token{AccessToken: "old", RefreshToken: "refresh", Expiry: time.Now().Add(time.Hour)})
	client.OAuth.TokenURL = oauthServer.URL
	if _, err := client.Identity(context.Background()); err != nil {
		t.Fatal(err)
	}
	if apiCalls != 2 {
		t.Fatalf("api calls = %d", apiCalls)
	}
}

func TestAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(writer, `{"error":{"code":400,"message":"bad filter","status":"INVALID_ARGUMENT"}}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	_, err := client.Identity(context.Background())
	apiError, ok := err.(*APIError)
	if !ok || apiError.Status != "INVALID_ARGUMENT" || !strings.Contains(err.Error(), "bad filter") {
		t.Fatalf("err = %#v", err)
	}
}

func TestRollupBody(t *testing.T) {
	var values map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || !strings.HasSuffix(request.URL.Path, ":rollUp") {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		_ = json.NewDecoder(request.Body).Decode(&values)
		_, _ = io.WriteString(writer, `{"rollupDataPoints":[]}`)
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "access", Expiry: time.Now().Add(time.Hour)})
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	_, err := client.Rollup(context.Background(), "steps", PhysicalRollupOptions{Start: start, End: start.Add(24 * time.Hour), Window: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if values["windowSize"] != "3600s" {
		t.Fatalf("body = %#v", values)
	}
}

func testClient(t *testing.T, baseURL string, token *Token) *Client {
	t.Helper()
	store := NewFileTokenStore(filepath.Join(t.TempDir(), "token.json"))
	if err := store.Save(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	oauth := NewOAuthClient("client", "secret")
	client, err := NewClient(store, oauth)
	if err != nil {
		t.Fatal(err)
	}
	client.BaseURL = baseURL
	client.Now = time.Now
	return client
}
