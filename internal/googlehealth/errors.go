package googlehealth

import "fmt"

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
