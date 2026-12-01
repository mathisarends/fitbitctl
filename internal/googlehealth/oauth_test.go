package googlehealth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuthorizeURLUsesPKCEAndOfflineAccess(t *testing.T) {
	session := &AuthSession{State: "state", Verifier: "verifier", RedirectURI: "http://localhost/callback", Scopes: []string{ScopeHealth}}
	raw, err := AuthorizeURL("client", session)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(raw)
	query := parsed.Query()
	for key, expected := range map[string]string{
		"client_id": "client", "state": "state", "access_type": "offline",
		"prompt": "consent", "code_challenge_method": "S256", "code_challenge": PKCEChallenge("verifier"),
	} {
		if query.Get(key) != expected {
			t.Errorf("%s = %q, want %q", key, query.Get(key), expected)
		}
	}
}

func TestParseAuthorizationResultChecksState(t *testing.T) {
	if _, err := ParseAuthorizationResult("https://localhost/callback?code=ok&state=wrong", "right"); err == nil {
		t.Fatal("expected state error")
	}
	code, err := ParseAuthorizationResult("https://localhost/callback?code=ok&state=right", "right")
	if err != nil || code != "ok" {
		t.Fatalf("code=%q err=%v", code, err)
	}
}

func TestOAuthExchangeAndRefresh(t *testing.T) {
	now := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		body, _ := io.ReadAll(request.Body)
		values, _ := url.ParseQuery(string(body))
		if values.Get("client_id") != "client" || values.Get("client_secret") != "secret" {
			t.Errorf("credentials missing: %s", body)
		}
		writer.Header().Set("Content-Type", "application/json")
		if values.Get("grant_type") == "authorization_code" {
			if values.Get("code_verifier") != "verify" {
				t.Errorf("verifier = %q", values.Get("code_verifier"))
			}
			_, _ = io.WriteString(writer, `{"access_token":"access","refresh_token":"refresh","token_type":"Bearer","expires_in":3600}`)
			return
		}
		_, _ = io.WriteString(writer, `{"access_token":"next","token_type":"Bearer","expires_in":3600}`)
	}))
	defer server.Close()
	client := NewOAuthClient("client", "secret")
	client.TokenURL = server.URL
	client.Now = func() time.Time { return now }
	token, err := client.Exchange(context.Background(), "code", &AuthSession{Verifier: "verify", RedirectURI: "http://localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if token.AccessToken != "access" || token.RefreshToken != "refresh" || !token.Expiry.Equal(now.Add(time.Hour)) {
		t.Fatalf("unexpected token: %+v", token)
	}
	refreshed, err := client.Refresh(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.AccessToken != "next" || refreshed.RefreshToken != "refresh" || calls != 2 {
		t.Fatalf("unexpected refresh: %+v calls=%d", refreshed, calls)
	}
}

func TestFileTokenStoreRoundTripAndReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "token.json")
	store := NewFileTokenStore(path)
	ctx := context.Background()
	for _, access := range []string{"first", "second"} {
		if err := store.Save(ctx, &Token{AccessToken: access, Expiry: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	token, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if token.AccessToken != "second" {
		t.Fatalf("access token = %q", token.AccessToken)
	}
	if err := store.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if token, err := store.Load(ctx); err != nil || token != nil {
		t.Fatalf("after delete token=%v err=%v", token, err)
	}
}

func TestOAuthErrorDoesNotExposeWholeResponseRequirement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(writer, `{"error":"invalid_grant","error_description":"expired code"}`)
	}))
	defer server.Close()
	client := NewOAuthClient("client", "secret")
	client.TokenURL = server.URL
	_, err := client.Refresh(context.Background(), &Token{RefreshToken: "refresh"})
	if err == nil || !strings.Contains(err.Error(), "expired code") {
		t.Fatalf("err = %v", err)
	}
}

func TestTokenEndpointDeadline(t *testing.T) {
	for _, operation := range []string{"exchange", "refresh"} {
		for _, mode := range []string{"request timeout", "caller deadline", "caller cancellation"} {
			t.Run(operation+"/"+mode, func(t *testing.T) {
				started := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					writer.WriteHeader(http.StatusOK)
					writer.(http.Flusher).Flush()
					close(started)
					<-request.Context().Done()
				}))
				defer server.Close()
				client := NewOAuthClient("client", "secret")
				client.TokenURL = server.URL
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				want := context.DeadlineExceeded
				switch mode {
				case "request timeout":
					client.requestTimeout = 100 * time.Millisecond
				case "caller deadline":
					var cancelEarlier context.CancelFunc
					ctx, cancelEarlier = context.WithTimeout(ctx, 100*time.Millisecond)
					defer cancelEarlier()
				case "caller cancellation":
					want = context.Canceled
					go func() {
						select {
						case <-started:
							cancel()
						case <-ctx.Done():
						}
					}()
				}
				start := time.Now()
				var err error
				if operation == "exchange" {
					_, err = client.Exchange(ctx, "code", &AuthSession{Verifier: "verifier"})
				} else {
					_, err = client.Refresh(ctx, &Token{RefreshToken: "refresh"})
				}
				if !errors.Is(err, want) || time.Since(start) > 3*time.Second {
					t.Fatalf("got %v after %v, want %v", err, time.Since(start), want)
				}
			})
		}
	}
}
