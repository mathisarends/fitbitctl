package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

type commandError struct {
	Code     string
	Message  string
	Hint     string
	Status   int
	ExitCode int
	Cause    error
}

func (e *commandError) Error() string { return e.Message }
func (e *commandError) Unwrap() error { return e.Cause }

func writeError(writer io.Writer, asJSON bool, err error) int {
	converted := classifyError(err)
	if asJSON {
		payload := struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Hint    string `json:"hint,omitempty"`
				Status  int    `json:"status,omitempty"`
			} `json:"error"`
		}{}
		payload.Error.Code = converted.Code
		payload.Error.Message = converted.Message
		payload.Error.Hint = converted.Hint
		payload.Error.Status = converted.Status
		encoder := json.NewEncoder(writer)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(payload)
	} else {
		_, _ = fmt.Fprintf(writer, "error: %s\n", converted.Message)
		if converted.Hint != "" {
			_, _ = fmt.Fprintf(writer, "hint: %s\n", converted.Hint)
		}
	}
	return converted.ExitCode
}

func classifyError(err error) *commandError {
	var commandErr *commandError
	if errors.As(err, &commandErr) {
		return commandErr
	}
	var inputErr *googlehealth.InputError
	if errors.As(err, &inputErr) {
		return &commandError{Code: inputErr.Code, Message: inputErr.Message, ExitCode: 2, Cause: err}
	}
	var tokenErr *googlehealth.TokenRequestError
	if errors.As(err, &tokenErr) {
		code := "token_exchange_failed"
		if tokenErr.Operation == "refresh" {
			code = "refresh_failed"
		}
		result := &commandError{Code: code, Message: err.Error(), ExitCode: 1, Cause: err}
		var endpointErr *googlehealth.OAuthEndpointError
		if errors.As(tokenErr, &endpointErr) {
			result.Status = endpointErr.StatusCode
			if endpointErr.CredentialsRejected() {
				result.ExitCode = 3
			}
		}
		return result
	}
	var apiErr *googlehealth.APIError
	if errors.As(err, &apiErr) {
		exitCode := 1
		code := strings.ToLower(apiErr.Status)
		if code == "" {
			code = "api_error"
		}
		if apiErr.StatusCode == 401 || apiErr.StatusCode == 403 {
			exitCode = 3
		}
		if apiErr.StatusCode == 404 {
			exitCode = 4
		}
		return &commandError{Code: code, Message: apiErr.Message, Status: apiErr.StatusCode, ExitCode: exitCode, Cause: err}
	}
	message := err.Error()
	if errors.Is(err, googlehealth.ErrNotAuthenticated) || errors.Is(err, googlehealth.ErrNoRefreshToken) {
		return &commandError{Code: "auth_required", Message: message, Hint: "Run `fitbitctl auth login --open`.", ExitCode: 3, Cause: err}
	}
	return &commandError{Code: "runtime_error", Message: message, ExitCode: 1, Cause: err}
}
