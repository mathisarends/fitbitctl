package googlehealth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPaginationPreservesCollectionsFirstSeenOnLaterPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Query().Get("pageToken") {
		case "":
			_, _ = io.WriteString(writer, `{"nextPageToken":"second"}`)
		case "second":
			_, _ = io.WriteString(writer, `{"dataPoints":[{"steps":{"count":"42"}}],"nextPageToken":"third"}`)
		case "third":
			_, _ = io.WriteString(writer, `{"dataPoints":[{"steps":{"count":"43"}}]}`)
		default:
			t.Errorf("unexpected request %s", request.URL)
			writer.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
	single, err := client.ListData(t.Context(), "steps", "list", ListOptions{})
	if err != nil || string(single) != `{"nextPageToken":"second"}` {
		t.Errorf("single page=%s err=%v", single, err)
	}
	all, err := client.ListData(t.Context(), "steps", "list", ListOptions{AllPages: true})
	if err != nil || string(all) != `{"dataPoints":[{"steps":{"count":"42"}},{"steps":{"count":"43"}}]}` {
		t.Errorf("all pages=%s err=%v", all, err)
	}
}

func TestPaginationDetectsCyclesIncludingInitialCursor(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				if request.Method != method {
					t.Errorf("method = %s", request.Method)
				}
				cursor := request.URL.Query().Get("pageToken")
				if method == http.MethodPost {
					var body struct{ PageToken string }
					if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					cursor = body.PageToken
				}
				switch cursor {
				case "initial":
					_, _ = io.WriteString(writer, `{"nextPageToken":"next"}`)
				case "next":
					_, _ = io.WriteString(writer, `{"nextPageToken":"initial"}`)
				default:
					t.Errorf("unexpected cursor %q", cursor)
					writer.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
			var err error
			if method == http.MethodGet {
				_, err = client.ListData(t.Context(), "steps", "list", ListOptions{AllPages: true, PageToken: "initial"})
			} else {
				start := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
				options := PhysicalRollupOptions{Start: start, End: start.Add(time.Hour), Window: time.Minute, AllPages: true, PageToken: "initial"}
				_, err = client.Rollup(t.Context(), "steps", options)
			}
			if err == nil || !strings.Contains(err.Error(), "repeated a pagination cursor") || calls.Load() != 2 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestPaginationCapsUniqueCursors(t *testing.T) {
	var calls int
	client := &Client{}
	_, err := client.collectPages(t.Context(), "", true, func(context.Context, string) (json.RawMessage, error) {
		calls++
		return json.RawMessage(fmt.Sprintf(`{"nextPageToken":"%d"}`, calls)), nil
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds 1000 pages") || calls != 1000 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestDataRequestDeadlineCancelsStalledResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "{")
		if err := http.NewResponseController(writer).Flush(); err != nil {
			return
		}
		<-request.Context().Done()
	}))
	defer server.Close()
	client := testClient(t, server.URL, &Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)})
	client.RequestTimeout = 250 * time.Millisecond
	_, err := client.ListData(t.Context(), "steps", "list", ListOptions{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v, want deadline exceeded", err)
	}
}
