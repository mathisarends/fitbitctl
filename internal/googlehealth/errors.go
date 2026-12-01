package googlehealth

import (
	"errors"
	"fmt"
	"net/http"
)

var (
	ErrNotAuthenticated = errors.New("not authenticated; run `fitbitctl auth login`")
	ErrNoRefreshToken   = errors.New("OAuth token cannot be refreshed; run `fitbitctl auth login`")
)

type InputError struct {
	Code    string
	Message string
}

func (e *InputError) Error() string { return e.Message }

type TokenRequestError struct {
	Operation string
	Cause     error
}

func (e *TokenRequestError) Error() string { return e.Cause.Error() }
func (e *TokenRequestError) Unwrap() error { return e.Cause }

type OAuthEndpointError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *OAuthEndpointError) Error() string {
	return fmt.Sprintf("OAuth token endpoint returned %d: %s", e.StatusCode, e.Message)
}

func (e *OAuthEndpointError) CredentialsRejected() bool {
	if e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden {
		return true
	}
	if e.StatusCode == http.StatusBadRequest {
		switch e.Code {
		case "invalid_grant", "invalid_client", "unauthorized_client", "access_denied", "invalid_token":
			return true
		}
	}
	return false
}

type APIError struct {
	StatusCode int
	Status     string
	Message    string
	Body       []byte
}

func (e *APIError) Error() string {
	if e.Status != "" {
		return fmt.Sprintf("Google Health API returned %d %s: %s", e.StatusCode, e.Status, e.Message)
	}
	return fmt.Sprintf("Google Health API returned %d: %s", e.StatusCode, e.Message)
}
