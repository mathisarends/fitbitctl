package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

type authURLCommand struct {
	Scopes string `help:"Comma-separated read scopes or aliases." placeholder:"SCOPE,..."`
}

type authLoginCommand struct {
	Code    string        `help:"Authorization code or complete callback URL from auth url."`
	Scopes  string        `help:"Comma-separated read scopes or aliases for an interactive login." placeholder:"SCOPE,..."`
	Open    bool          `help:"Open the authorization URL in the system browser."`
	Timeout time.Duration `help:"Maximum time to wait for the loopback callback." default:"5m"`
}

type authStatusCommand struct {
	ShowSecrets bool `help:"Include access and refresh tokens in output."`
}

type authRefreshCommand struct{}
type authLogoutCommand struct{}

type authURLOutput struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
	Scopes    []string  `json:"scopes"`
}

type authLoginOutput struct {
	Authenticated bool      `json:"authenticated"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Scopes        []string  `json:"scopes"`
}

type authRefreshOutput struct {
	Refreshed bool      `json:"refreshed"`
	ExpiresAt time.Time `json:"expiresAt"`
	Scopes    []string  `json:"scopes"`
}

func (command *authURLCommand) Run(runtime *Runtime) error {
	if err := runtime.validateOutputFields(authURLOutput{}); err != nil {
		return err
	}
	if err := runtime.requireClientID(); err != nil {
		return err
	}
	scopes, err := parseScopes(command.Scopes)
	if err != nil {
		return &commandError{Code: "invalid_scope", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	session, err := googlehealth.NewAuthSession(runtime.config.RedirectURI, scopes, time.Now())
	if err != nil {
		return err
	}
	if err := googlehealth.NewAuthSessionStore(runtime.config.TokenPath).Save(runtime.ctx, session); err != nil {
		return fmt.Errorf("save auth session: %w", err)
	}
	authorizeURL, err := googlehealth.AuthorizeURL(runtime.config.ClientID, session)
	if err != nil {
		return err
	}
	value := authURLOutput{URL: authorizeURL, ExpiresAt: session.CreatedAt.Add(15 * time.Minute), Scopes: scopes}
	return runtime.output(value, func() error {
		_, err := fmt.Fprintln(runtime.stdout, authorizeURL)
		return err
	})
}

func (command *authLoginCommand) Run(runtime *Runtime) error {
	if err := runtime.validateOutputFields(authLoginOutput{}); err != nil {
		return err
	}
	oauth, err := runtime.oauthClient()
	if err != nil {
		return err
	}
	sessionStore := googlehealth.NewAuthSessionStore(runtime.config.TokenPath)
	var session *googlehealth.AuthSession
	result := strings.TrimSpace(command.Code)
	if result != "" {
		session, err = sessionStore.Load(runtime.ctx)
		if err != nil {
			return fmt.Errorf("load auth session: %w", err)
		}
		if session == nil {
			return &commandError{Code: "auth_session_missing", Message: "no pending PKCE session", Hint: "Run `fitbitctl auth url` first, then retry with --code.", ExitCode: 3}
		}
	} else {
		if runtime.root.NoInput || runtime.root.JSON || runtime.root.Fields != "" {
			return &commandError{Code: "input_required", Message: "interactive login is disabled", Hint: "Run `fitbitctl auth url --json`, then `fitbitctl auth login --code CALLBACK --json --no-input`.", ExitCode: 3}
		}
		scopes, scopeErr := parseScopes(command.Scopes)
		if scopeErr != nil {
			return &commandError{Code: "invalid_scope", Message: scopeErr.Error(), ExitCode: 2, Cause: scopeErr}
		}
		session, err = googlehealth.NewAuthSession(runtime.config.RedirectURI, scopes, time.Now())
		if err != nil {
			return err
		}
		if err := sessionStore.Save(runtime.ctx, session); err != nil {
			return fmt.Errorf("save auth session: %w", err)
		}
		authorizeURL, err := googlehealth.AuthorizeURL(runtime.config.ClientID, session)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(runtime.stderr, "Authorize fitbitctl at:\n%s\n", authorizeURL)
		ctx, cancel := context.WithTimeout(runtime.ctx, command.Timeout)
		defer cancel()
		result, err = waitForCallback(ctx, runtime.config.RedirectURI, authorizeURL, command.Open)
		if err != nil {
			return err
		}
	}
	if time.Since(session.CreatedAt) > 15*time.Minute {
		return &commandError{Code: "auth_session_expired", Message: "pending OAuth session is older than 15 minutes", Hint: "Run `fitbitctl auth url` again.", ExitCode: 3}
	}
	code, err := googlehealth.ParseAuthorizationResult(result, session.State)
	if err != nil {
		return &commandError{Code: "authorization_failed", Message: err.Error(), ExitCode: 3, Cause: err}
	}
	token, err := oauth.Exchange(runtime.ctx, code, session)
	if err != nil {
		return &commandError{Code: "token_exchange_failed", Message: err.Error(), ExitCode: 3, Cause: err}
	}
	if token.RefreshToken == "" {
		return &commandError{Code: "refresh_token_missing", Message: "Google did not return a refresh token", Hint: "Revoke the app grant and run login again with explicit consent.", ExitCode: 3}
	}
	if err := googlehealth.NewFileTokenStore(runtime.config.TokenPath).Save(runtime.ctx, token); err != nil {
		return fmt.Errorf("save OAuth token: %w", err)
	}
	_ = sessionStore.Delete(runtime.ctx)
	value := authLoginOutput{Authenticated: true, ExpiresAt: token.Expiry, Scopes: strings.Fields(token.Scope)}
	return runtime.output(value, func() error {
		_, err := fmt.Fprintf(runtime.stdout, "Authenticated. Token expires at %s.\n", token.Expiry.Format(time.RFC3339))
		return err
	})
}

func (command *authStatusCommand) Run(runtime *Runtime) error {
	store := googlehealth.NewFileTokenStore(runtime.config.TokenPath)
	token, err := store.Load(runtime.ctx)
	if err != nil {
		return fmt.Errorf("load OAuth token: %w", err)
	}
	value := map[string]any{"authenticated": token != nil, "tokenPath": store.Path()}
	optionalFields := []string{"expiresAt", "expired", "scopes", "hasRefreshToken"}
	if command.ShowSecrets {
		optionalFields = append(optionalFields, "accessToken", "refreshToken")
	}
	if token != nil {
		value["expiresAt"] = token.Expiry
		value["expired"] = token.Expired(time.Now())
		value["scopes"] = strings.Fields(token.Scope)
		value["hasRefreshToken"] = token.RefreshToken != ""
		if command.ShowSecrets {
			value["accessToken"] = token.AccessToken
			value["refreshToken"] = token.RefreshToken
		}
	}
	return runtime.output(value, func() error {
		if token == nil {
			_, err := fmt.Fprintf(runtime.stdout, "Not authenticated\nToken: %s\n", store.Path())
			return err
		}
		_, err := fmt.Fprintf(runtime.stdout, "Authenticated: yes\nExpires: %s\nExpired: %t\nRefresh token: %t\nToken: %s\n", token.Expiry.Format(time.RFC3339), token.Expired(time.Now()), token.RefreshToken != "", store.Path())
		if command.ShowSecrets {
			_, _ = fmt.Fprintf(runtime.stdout, "Access token: %s\nRefresh token value: %s\n", token.AccessToken, token.RefreshToken)
		}
		return err
	}, optionalFields...)
}

func (*authRefreshCommand) Run(runtime *Runtime) error {
	if err := runtime.validateOutputFields(authRefreshOutput{}); err != nil {
		return err
	}
	oauth, err := runtime.oauthClient()
	if err != nil {
		return err
	}
	store := googlehealth.NewFileTokenStore(runtime.config.TokenPath)
	token, err := store.Load(runtime.ctx)
	if err != nil {
		return err
	}
	if token == nil || token.RefreshToken == "" {
		return &commandError{Code: "auth_required", Message: "no refresh token is available", Hint: "Run `fitbitctl auth login --open`.", ExitCode: 3}
	}
	refreshed, err := oauth.Refresh(runtime.ctx, token.RefreshToken)
	if err != nil {
		return &commandError{Code: "refresh_failed", Message: err.Error(), ExitCode: 3, Cause: err}
	}
	if err := store.Save(runtime.ctx, refreshed); err != nil {
		return err
	}
	value := authRefreshOutput{Refreshed: true, ExpiresAt: refreshed.Expiry, Scopes: strings.Fields(refreshed.Scope)}
	return runtime.output(value, func() error {
		_, err := fmt.Fprintf(runtime.stdout, "Token refreshed; expires at %s.\n", refreshed.Expiry.Format(time.RFC3339))
		return err
	})
}

func (*authLogoutCommand) Run(runtime *Runtime) error {
	value := map[string]any{"authenticated": false}
	if err := runtime.validateOutputFields(value); err != nil {
		return err
	}
	if err := googlehealth.NewFileTokenStore(runtime.config.TokenPath).Delete(runtime.ctx); err != nil {
		return fmt.Errorf("delete OAuth token: %w", err)
	}
	_ = googlehealth.NewAuthSessionStore(runtime.config.TokenPath).Delete(runtime.ctx)
	return runtime.output(value, func() error {
		_, err := fmt.Fprintln(runtime.stdout, "Local OAuth credentials deleted.")
		return err
	})
}

func parseScopes(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return append([]string(nil), googlehealth.DefaultReadScopes...), nil
	}
	aliases := map[string]string{
		"activity": googlehealth.ScopeActivity, "activity_and_fitness": googlehealth.ScopeActivity,
		"ecg": googlehealth.ScopeECG, "health": googlehealth.ScopeHealth,
		"health_metrics_and_measurements": googlehealth.ScopeHealth, "irn": googlehealth.ScopeIRN,
		"location": googlehealth.ScopeLocation, "nutrition": googlehealth.ScopeNutrition,
		"profile": googlehealth.ScopeProfile, "settings": googlehealth.ScopeSettings, "sleep": googlehealth.ScopeSleep,
	}
	allowed := map[string]bool{}
	for _, scope := range googlehealth.DefaultReadScopes {
		allowed[scope] = true
	}
	var result []string
	seen := map[string]bool{}
	for _, requested := range splitCSV(value) {
		scope := requested
		if alias, ok := aliases[strings.ToLower(requested)]; ok {
			scope = alias
		} else if !strings.HasPrefix(scope, "https://") {
			scope = "https://www.googleapis.com/auth/googlehealth." + strings.TrimPrefix(scope, "googlehealth.")
		}
		if !allowed[scope] {
			return nil, fmt.Errorf("unsupported read scope %q", requested)
		}
		if !seen[scope] {
			seen[scope] = true
			result = append(result, scope)
		}
	}
	return result, nil
}

func waitForCallback(ctx context.Context, redirectURI, authorizeURL string, shouldOpen bool) (string, error) {
	redirect, err := url.Parse(redirectURI)
	if err != nil {
		return "", fmt.Errorf("parse redirect URI: %w", err)
	}
	if redirect.Scheme != "http" || !isLoopbackHost(redirect.Hostname()) || redirect.Port() == "" {
		return "", errors.New("interactive login requires an http://localhost:PORT callback")
	}
	listener, err := net.Listen("tcp", redirect.Host)
	if err != nil {
		return "", fmt.Errorf("listen for OAuth callback at %s: %w", redirect.Host, err)
	}
	defer func() { _ = listener.Close() }()
	result := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second}
	server.Handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != redirect.Path {
			http.NotFound(writer, request)
			return
		}
		callback := *request.URL
		callback.Scheme = "http"
		callback.Host = request.Host
		select {
		case result <- callback.String():
		default:
		}
		writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(writer, "Authorization received. You can close this window.\n")
	})
	serveError := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveError <- err
		}
	}()
	if shouldOpen {
		if err := openBrowser(authorizeURL); err != nil {
			_ = server.Close()
			return "", err
		}
	}
	select {
	case callback := <-result:
		_ = server.Shutdown(context.Background())
		return callback, nil
	case err := <-serveError:
		return "", fmt.Errorf("serve OAuth callback: %w", err)
	case <-ctx.Done():
		_ = server.Close()
		return "", fmt.Errorf("wait for OAuth callback: %w", ctx.Err())
	}
}

func isLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}
