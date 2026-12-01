package googlehealth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	AuthorizeEndpoint   = "https://accounts.google.com/o/oauth2/v2/auth"
	TokenEndpoint       = "https://oauth2.googleapis.com/token"
	tokenRequestTimeout = 30 * time.Second
)

type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

type OAuthClient struct {
	ClientID       string
	ClientSecret   string
	Doer           HTTPDoer
	Now            func() time.Time
	TokenURL       string
	requestTimeout time.Duration
}

func NewOAuthClient(clientID, clientSecret string) *OAuthClient {
	return &OAuthClient{ClientID: clientID, ClientSecret: clientSecret, Doer: http.DefaultClient, Now: time.Now, TokenURL: TokenEndpoint}
}

func NewAuthSession(redirectURI string, scopes []string, now time.Time) (*AuthSession, error) {
	state, err := randomURLSafe(32)
	if err != nil {
		return nil, fmt.Errorf("generate OAuth state: %w", err)
	}
	verifier, err := randomURLSafe(64)
	if err != nil {
		return nil, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	return &AuthSession{State: state, Verifier: verifier, RedirectURI: redirectURI, Scopes: append([]string(nil), scopes...), CreatedAt: now.UTC()}, nil
}

func randomURLSafe(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func PKCEChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func AuthorizeURL(clientID string, session *AuthSession) (string, error) {
	if strings.TrimSpace(clientID) == "" {
		return "", errors.New("client ID must not be empty")
	}
	if session == nil || session.State == "" || session.Verifier == "" || session.RedirectURI == "" || len(session.Scopes) == 0 {
		return "", errors.New("auth session is incomplete")
	}
	endpoint, err := url.Parse(AuthorizeEndpoint)
	if err != nil {
		return "", err
	}
	query := endpoint.Query()
	query.Set("client_id", clientID)
	query.Set("redirect_uri", session.RedirectURI)
	query.Set("response_type", "code")
	query.Set("scope", strings.Join(session.Scopes, " "))
	query.Set("state", session.State)
	query.Set("access_type", "offline")
	query.Set("include_granted_scopes", "true")
	query.Set("prompt", "consent")
	query.Set("code_challenge", PKCEChallenge(session.Verifier))
	query.Set("code_challenge_method", "S256")
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}

// ParseAuthorizationResult accepts either a raw code or a complete callback URL.
func ParseAuthorizationResult(input, expectedState string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errors.New("authorization code is empty")
	}
	parsed, err := url.Parse(input)
	if err == nil && parsed.IsAbs() {
		query := parsed.Query()
		if oauthError := query.Get("error"); oauthError != "" {
			return "", fmt.Errorf("authorization rejected: %s", oauthError)
		}
		if expectedState != "" && query.Get("state") != expectedState {
			return "", errors.New("OAuth state mismatch")
		}
		input = query.Get("code")
	}
	if input == "" {
		return "", errors.New("callback does not contain an authorization code")
	}
	return input, nil
}

func (c *OAuthClient) Exchange(ctx context.Context, code string, session *AuthSession) (*Token, error) {
	if session == nil {
		return nil, errors.New("auth session is required")
	}
	token, err := c.requestToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {session.RedirectURI},
		"code_verifier": {session.Verifier},
	}, "")
	if err != nil {
		return nil, &TokenRequestError{Operation: "exchange", Cause: err}
	}
	return token, nil
}

func (c *OAuthClient) Refresh(ctx context.Context, previous *Token) (*Token, error) {
	if previous == nil || previous.RefreshToken == "" {
		return nil, ErrNoRefreshToken
	}
	token, err := c.requestToken(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {previous.RefreshToken}}, previous.Scope)
	if err != nil {
		return nil, &TokenRequestError{Operation: "refresh", Cause: err}
	}
	if token.RefreshToken == "" {
		token.RefreshToken = previous.RefreshToken
	}
	return token, nil
}

func (c *OAuthClient) requestToken(ctx context.Context, form url.Values, fallbackScope string) (*Token, error) {
	timeout := c.requestTimeout
	if timeout <= 0 {
		timeout = tokenRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	doer, now, endpoint := c.Doer, c.Now, c.TokenURL
	if doer == nil {
		doer = http.DefaultClient
	}
	if now == nil {
		now = time.Now
	}
	if endpoint == "" {
		endpoint = TokenEndpoint
	}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := doer.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request OAuth token: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read OAuth response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var failure struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &failure)
		message := failure.ErrorDescription
		if message == "" {
			message = failure.Error
		}
		if message == "" {
			message = strings.TrimSpace(string(body))
		}
		if message == "" {
			message = http.StatusText(response.StatusCode)
		}
		return nil, &OAuthEndpointError{StatusCode: response.StatusCode, Code: failure.Error, Message: message}
	}
	var result struct {
		AccessToken  string  `json:"access_token"`
		TokenType    string  `json:"token_type"`
		RefreshToken string  `json:"refresh_token"`
		Scope        *string `json:"scope"`
		ExpiresIn    int64   `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode OAuth response: %w", err)
	}
	if result.AccessToken == "" || result.ExpiresIn <= 0 {
		return nil, errors.New("OAuth response is missing an access token or expiry")
	}
	scope := fallbackScope
	if result.Scope != nil {
		scope = *result.Scope
	}
	return &Token{
		AccessToken: result.AccessToken, TokenType: result.TokenType,
		RefreshToken: result.RefreshToken, Scope: scope,
		Expiry: now().UTC().Add(time.Duration(result.ExpiresIn) * time.Second),
	}, nil
}
