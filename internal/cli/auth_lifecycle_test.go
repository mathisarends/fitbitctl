package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestRefreshPreservesOrReplacesGrantedScopes(t *testing.T) {
	originalClient := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = originalClient })
	for _, mode := range []string{"explicit", "automatic"} {
		for _, test := range []struct {
			name, responseScope, stored, status string
		}{
			{"omitted", "", "old-a old-b", `["old-a","old-b"]`},
			{"replaced", `,"scope":"new"`, "new", `["new"]`},
			{"explicitly empty", `,"scope":""`, "", "[]"},
		} {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "token.json")
				store := googlehealth.NewFileTokenStore(path)
				expiry := time.Now().Add(time.Hour)
				command := []string{"auth", "refresh"}
				if mode == "automatic" {
					expiry = time.Now().Add(-time.Hour)
					command = []string{"account", "identity"}
				}
				token := &googlehealth.Token{AccessToken: "initial", RefreshToken: "refresh", Scope: "old-a old-b", Expiry: expiry}
				legacy, err := json.Marshal(token)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, legacy, 0o600); err != nil {
					t.Fatal(err)
				}
				http.DefaultClient = &http.Client{Transport: errorTestTransport(func(req *http.Request) (*http.Response, error) {
					payload := `{"healthUserId":"user"}`
					if req.URL.String() == googlehealth.TokenEndpoint {
						payload = `{"access_token":"refreshed","expires_in":3600` + test.responseScope + "}"
					} else if req.Header.Get("Authorization") != "Bearer refreshed" {
						t.Errorf("data request did not use refreshed token")
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
				})}
				args := []string{"--client-id=test", "--client-secret=test", "--token-path=" + path}
				if out, stderr, exit := runCLI(t, append(args, command...)...); exit != 0 {
					t.Fatalf("refresh exit=%d, stdout=%q, stderr=%q", exit, out, stderr)
				}
				saved, err := store.Load(t.Context())
				if err != nil || saved == nil || saved.AccessToken != "refreshed" || saved.Scope != test.stored {
					t.Fatalf("saved token=%+v err=%v, want scope %q", saved, err, test.stored)
				}
				out, stderr, exit := runCLI(t, append(args, "--compact", "--fields=scopes", "auth", "status")...)
				if exit != 0 || strings.TrimSpace(out) != `{"scopes":`+test.status+"}" {
					t.Fatalf("status exit=%d stdout=%q stderr=%q", exit, out, stderr)
				}
			})
		}
	}
}

func TestLogoutReportsPendingSessionDeletionFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token.json")
	store := googlehealth.NewFileTokenStore(path)
	if err := store.Save(t.Context(), &googlehealth.Token{AccessToken: "old"}); err != nil {
		t.Fatal(err)
	}
	sessionPath := path + ".auth"
	if err := os.Mkdir(sessionPath, 0o700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(sessionPath, "child")
	if err := os.WriteFile(child, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "--token-path=" + path, "auth", "logout"}
	if out, stderr, exit := runCLI(t, args...); exit != 1 || out != "" || !strings.Contains(stderr, "delete pending OAuth session") {
		t.Fatalf("failed cleanup exit=%d stdout=%q stderr=%q", exit, out, stderr)
	}
	if token, err := store.Load(t.Context()); err != nil || token != nil {
		t.Fatalf("OAuth token after failed cleanup=%+v err=%v", token, err)
	}
	for _, path := range []string{child, sessionPath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := googlehealth.NewAuthSessionStore(path).Save(t.Context(), &googlehealth.AuthSession{State: "state", Verifier: "verifier"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if out, stderr, exit := runCLI(t, args...); exit != 0 || !strings.Contains(out, `"authenticated": false`) {
			t.Fatalf("logout exit=%d stdout=%q stderr=%q", exit, out, stderr)
		}
		if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
			t.Fatalf("pending session still present: stat error %v", err)
		}
	}
}

func TestRefreshCannotOverwriteCredentialsChangedByAnotherProcess(t *testing.T) {
	for _, refresh := range []string{"explicit", "automatic"} {
		for _, change := range []string{"logout", "login"} {
			t.Run(refresh+"/"+change, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "token.json")
				store := googlehealth.NewFileTokenStore(path)
				if err := store.Save(t.Context(), &googlehealth.Token{
					AccessToken: "old", RefreshToken: "old-refresh", Expiry: time.Now().Add(-time.Hour),
				}); err != nil {
					t.Fatal(err)
				}
				started, release := make(chan struct{}), make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					switch request.FormValue("grant_type") {
					case "refresh_token":
						close(started)
						select {
						case <-release:
							_, _ = io.WriteString(writer, `{"access_token":"late","expires_in":3600}`)
						case <-request.Context().Done():
						}
					case "authorization_code":
						_, _ = io.WriteString(writer, `{"access_token":"new-login","refresh_token":"new-refresh","expires_in":3600}`)
					default:
						http.Error(writer, "unexpected request", http.StatusBadRequest)
					}
				}))
				defer server.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				command := func(args ...string) *exec.Cmd {
					childArgs := []string{"-test.run=^TestAuthLifecycleProcess$", "--", "--json",
						"--client-id=test", "--client-secret=test", "--token-path=" + path, "--api-url=" + server.URL}
					cmd := exec.CommandContext(ctx, os.Args[0], append(childArgs, args...)...)
					cmd.Env = append(os.Environ(), "FITBITCTL_TEST_TOKEN_ENDPOINT="+server.URL)
					cmd.Dir = dir
					return cmd
				}
				args := []string{"auth", "refresh"}
				if refresh == "automatic" {
					args = []string{"account", "identity"}
				}
				child := command(args...)
				var output bytes.Buffer
				child.Stdout, child.Stderr = &output, &output
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- child.Wait() }()
				select {
				case <-started:
				case err := <-done:
					t.Fatalf("refresh exited before reaching endpoint (%v): %s", err, &output)
				case <-ctx.Done():
					<-done
					t.Fatalf("refresh did not reach endpoint: %s", &output)
				}
				changeArgs := []string{"auth", change}
				if change == "login" {
					if err := googlehealth.NewAuthSessionStore(path).Save(t.Context(), &googlehealth.AuthSession{
						State: "state", Verifier: "verifier", RedirectURI: "http://localhost", CreatedAt: time.Now(),
					}); err != nil {
						t.Fatal(err)
					}
					changeArgs = append(changeArgs, "--code=test")
				}
				changedOutput, changedErr := command(changeArgs...).CombinedOutput()
				close(release)
				refreshErr := <-done
				if changedErr != nil || refreshErr == nil {
					t.Fatalf("change=%v (%s), refresh=%v (%s)", changedErr, changedOutput, refreshErr, &output)
				}
				saved, err := store.Load(t.Context())
				if err != nil || (change == "logout" && saved != nil) ||
					(change == "login" && (saved == nil || saved.AccessToken != "new-login")) {
					t.Fatalf("after %s token=%+v err=%v", change, saved, err)
				}
			})
		}
	}
}

func TestAuthLifecycleProcess(t *testing.T) {
	endpoint := os.Getenv("FITBITCTL_TEST_TOKEN_ENDPOINT")
	if endpoint == "" {
		return
	}
	http.DefaultClient = &http.Client{Transport: errorTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != googlehealth.TokenEndpoint {
			return nil, fmt.Errorf("unexpected request to %s", request.URL)
		}
		redirected, err := http.NewRequestWithContext(request.Context(), request.Method, endpoint, request.Body)
		if err != nil {
			return nil, err
		}
		redirected.Header = request.Header.Clone()
		return http.DefaultTransport.RoundTrip(redirected)
	})}
	os.Exit(Run(t.Context(), os.Args[3:], os.Stdin, os.Stdout, os.Stderr))
}
