package googlehealth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DefaultBaseURL = "https://health.googleapis.com"
const maxResponseBytes = 50 << 20

type Client struct {
	BaseURL     string
	Doer        HTTPDoer
	Store       TokenStore
	OAuth       *OAuthClient
	MaxAttempts int
	Now         func() time.Time
	Sleep       func(context.Context, time.Duration) error
	refreshMu   sync.Mutex
}

func NewClient(store TokenStore, oauth *OAuthClient) (*Client, error) {
	if store == nil {
		return nil, errors.New("token store must not be nil")
	}
	if oauth == nil {
		return nil, errors.New("OAuth client must not be nil")
	}
	return &Client{
		BaseURL: DefaultBaseURL, Doer: http.DefaultClient, Store: store, OAuth: oauth,
		MaxAttempts: 3, Now: time.Now, Sleep: sleepContext,
	}, nil
}

type ListOptions struct {
	Filter           string
	PageSize         int
	PageToken        string
	DataSourceFamily string
	AllPages         bool
}

type RollupOptions struct {
	Start            time.Time
	End              time.Time
	Window           time.Duration
	WindowDays       int
	PageSize         int
	DataSourceFamily string
	AllPages         bool
}

func (c *Client) Identity(ctx context.Context) (json.RawMessage, error) {
	return c.getJSON(ctx, "/v4/users/me/identity", nil)
}

func (c *Client) Profile(ctx context.Context) (json.RawMessage, error) {
	return c.getJSON(ctx, "/v4/users/me/profile", nil)
}

func (c *Client) Settings(ctx context.Context) (json.RawMessage, error) {
	return c.getJSON(ctx, "/v4/users/me/settings", nil)
}

func (c *Client) IRNProfile(ctx context.Context) (json.RawMessage, error) {
	return c.getJSON(ctx, "/v4/users/me/irnProfile", nil)
}

func (c *Client) ListDevices(ctx context.Context, options ListOptions) (json.RawMessage, error) {
	query := listQuery(options)
	return c.getPages(ctx, "/v4/users/me/pairedDevices", query, options.AllPages)
}

func (c *Client) GetDevice(ctx context.Context, id string) (json.RawMessage, error) {
	return c.getJSON(ctx, "/v4/users/me/pairedDevices/"+url.PathEscape(id), nil)
}

func (c *Client) ListData(ctx context.Context, typeID, operation string, options ListOptions) (json.RawMessage, error) {
	dataType, err := FindDataType(typeID)
	if err != nil {
		return nil, err
	}
	if operation != "list" && operation != "reconcile" {
		return nil, fmt.Errorf("invalid list operation %q", operation)
	}
	if !dataType.Supports(operation) {
		return nil, fmt.Errorf("data type %q does not support %s", typeID, operation)
	}
	if options.PageSize < 0 || options.PageSize > 10000 {
		return nil, errors.New("page size must be between 0 and 10000")
	}
	if (typeID == "exercise" || typeID == "sleep") && options.PageSize > 25 {
		return nil, fmt.Errorf("page size for %s must not exceed 25", typeID)
	}
	path := "/v4/users/me/dataTypes/" + url.PathEscape(typeID) + "/dataPoints"
	if operation == "reconcile" {
		path += ":reconcile"
	}
	query := listQuery(options)
	if operation == "reconcile" && options.DataSourceFamily != "" {
		query.Set("dataSourceFamily", "users/me/dataSourceFamilies/"+options.DataSourceFamily)
	}
	return c.getPages(ctx, path, query, options.AllPages)
}

func (c *Client) GetData(ctx context.Context, typeID, id string) (json.RawMessage, error) {
	dataType, err := FindDataType(typeID)
	if err != nil {
		return nil, err
	}
	if !dataType.Supports("get") {
		return nil, fmt.Errorf("data type %q does not support get", typeID)
	}
	path := "/v4/users/me/dataTypes/" + url.PathEscape(typeID) + "/dataPoints/" + url.PathEscape(id)
	return c.getJSON(ctx, path, nil)
}

func (c *Client) Rollup(ctx context.Context, typeID string, options RollupOptions) (json.RawMessage, error) {
	return c.rollup(ctx, typeID, "rollup", options)
}

func (c *Client) DailyRollup(ctx context.Context, typeID string, options RollupOptions) (json.RawMessage, error) {
	return c.rollup(ctx, typeID, "daily-rollup", options)
}

func (c *Client) rollup(ctx context.Context, typeID, operation string, options RollupOptions) (json.RawMessage, error) {
	dataType, err := FindDataType(typeID)
	if err != nil {
		return nil, err
	}
	if !dataType.Supports(operation) {
		return nil, fmt.Errorf("data type %q does not support %s", typeID, operation)
	}
	start, end := options.Start, options.End
	if operation == "daily-rollup" {
		start, end = civilDay(start), civilDay(end)
	}
	if options.Start.IsZero() || options.End.IsZero() || !end.After(start) {
		return nil, errors.New("rollup requires an end after start")
	}
	maxRange := 90 * 24 * time.Hour
	if typeID == "calories-in-heart-rate-zone" || typeID == "heart-rate" || typeID == "active-minutes" || typeID == "total-calories" {
		maxRange = 14 * 24 * time.Hour
	}
	if end.Sub(start) > maxRange {
		return nil, fmt.Errorf("range for %s exceeds API maximum of %s", typeID, maxRange)
	}
	if options.PageSize < 0 || options.PageSize > 10000 {
		return nil, errors.New("page size must be between 0 and 10000")
	}
	path := "/v4/users/me/dataTypes/" + url.PathEscape(typeID) + "/dataPoints:rollUp"
	body := map[string]any{"pageSize": options.PageSize}
	if options.DataSourceFamily != "" {
		body["dataSourceFamily"] = "users/me/dataSourceFamilies/" + options.DataSourceFamily
	}
	if operation == "rollup" {
		if options.Window <= 0 {
			return nil, errors.New("physical rollup window must be greater than zero")
		}
		body["range"] = map[string]string{"startTime": start.UTC().Format(time.RFC3339Nano), "endTime": end.UTC().Format(time.RFC3339Nano)}
		body["windowSize"] = formatGoogleDuration(options.Window)
	} else {
		path = strings.TrimSuffix(path, ":rollUp") + ":dailyRollUp"
		windowDays := options.WindowDays
		if windowDays == 0 {
			windowDays = 1
		}
		if windowDays < 1 {
			return nil, errors.New("daily rollup window must be at least one day")
		}
		body["range"] = map[string]any{"start": civilDate(start), "end": civilDate(end)}
		body["windowSizeDays"] = windowDays
	}
	return c.postPages(ctx, path, body, options.AllPages)
}

func (c *Client) ExportExerciseTCX(ctx context.Context, id string, partial bool) ([]byte, error) {
	query := url.Values{"alt": {"media"}}
	if partial {
		query.Set("partialData", "true")
	}
	path := "/v4/users/me/dataTypes/exercise/dataPoints/" + url.PathEscape(id) + ":exportExerciseTcx"
	return c.request(ctx, http.MethodGet, path, query, nil, "application/vnd.garmin.tcx+xml", true)
}

func listQuery(options ListOptions) url.Values {
	query := url.Values{}
	if options.Filter != "" {
		query.Set("filter", options.Filter)
	}
	if options.PageSize > 0 {
		query.Set("pageSize", strconv.Itoa(options.PageSize))
	}
	if options.PageToken != "" {
		query.Set("pageToken", options.PageToken)
	}
	return query
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	body, err := c.request(ctx, http.MethodGet, path, query, nil, "application/json", true)
	if err != nil {
		return nil, err
	}
	if !json.Valid(body) {
		return nil, errors.New("google health API returned invalid JSON")
	}
	return json.RawMessage(body), nil
}

func (c *Client) getPages(ctx context.Context, path string, query url.Values, allPages bool) (json.RawMessage, error) {
	var pages []json.RawMessage
	for {
		page, err := c.getJSON(ctx, path, query)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
		if !allPages {
			break
		}
		token, err := nextPageToken(page)
		if err != nil || token == "" {
			if err != nil {
				return nil, err
			}
			break
		}
		query.Set("pageToken", token)
	}
	return mergePages(pages)
}

func (c *Client) postPages(ctx context.Context, path string, requestBody map[string]any, allPages bool) (json.RawMessage, error) {
	var pages []json.RawMessage
	for {
		encoded, err := json.Marshal(requestBody)
		if err != nil {
			return nil, err
		}
		responseBody, err := c.request(ctx, http.MethodPost, path, nil, encoded, "application/json", true)
		if err != nil {
			return nil, err
		}
		page := json.RawMessage(responseBody)
		pages = append(pages, page)
		if !allPages {
			break
		}
		token, err := nextPageToken(page)
		if err != nil || token == "" {
			if err != nil {
				return nil, err
			}
			break
		}
		requestBody["pageToken"] = token
	}
	return mergePages(pages)
}

func nextPageToken(page json.RawMessage) (string, error) {
	var envelope struct {
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(page, &envelope); err != nil {
		return "", fmt.Errorf("decode page: %w", err)
	}
	return envelope.NextPageToken, nil
}

func mergePages(pages []json.RawMessage) (json.RawMessage, error) {
	if len(pages) == 1 {
		return pages[0], nil
	}
	combined := map[string]json.RawMessage{}
	for index, page := range pages {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(page, &object); err != nil {
			return nil, err
		}
		for key, value := range object {
			if key == "nextPageToken" {
				continue
			}
			if index == 0 {
				combined[key] = value
				continue
			}
			var existing, extra []json.RawMessage
			if json.Unmarshal(combined[key], &existing) == nil && json.Unmarshal(value, &extra) == nil {
				existing = append(existing, extra...)
				combined[key], _ = json.Marshal(existing)
			}
		}
	}
	encoded, err := json.Marshal(combined)
	return json.RawMessage(encoded), err
}

func (c *Client) request(ctx context.Context, method, path string, query url.Values, payload []byte, accept string, retryAuth bool) ([]byte, error) {
	token, err := c.requireToken(ctx)
	if err != nil {
		return nil, err
	}
	body, status, err := c.do(ctx, method, path, query, payload, accept, token.AccessToken)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized && retryAuth {
		if _, err := c.refresh(ctx, token); err != nil {
			return nil, err
		}
		return c.request(ctx, method, path, query, payload, accept, false)
	}
	if status < 200 || status >= 300 {
		return nil, decodeAPIError(status, body)
	}
	return body, nil
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, payload []byte, accept, accessToken string) ([]byte, int, error) {
	attempts := max(c.MaxAttempts, 1)
	for attempt := 0; attempt < attempts; attempt++ {
		endpoint := strings.TrimRight(c.BaseURL, "/") + path
		if len(query) > 0 {
			endpoint += "?" + query.Encode()
		}
		request, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, 0, err
		}
		request.Header.Set("Authorization", "Bearer "+accessToken)
		request.Header.Set("Accept", accept)
		if len(payload) > 0 {
			request.Header.Set("Content-Type", "application/json")
		}
		response, err := c.Doer.Do(request)
		if err != nil {
			if attempt+1 == attempts {
				return nil, 0, fmt.Errorf("request Google Health API: %w", err)
			}
			if err := c.Sleep(ctx, retryDelay(attempt, "", c.Now())); err != nil {
				return nil, 0, err
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
		_ = response.Body.Close()
		if readErr != nil {
			return nil, response.StatusCode, fmt.Errorf("read Google Health response: %w", readErr)
		}
		if len(body) > maxResponseBytes {
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				return nil, response.StatusCode, fmt.Errorf("Google Health response exceeds the %d MiB limit", maxResponseBytes>>20)
			}
			body = body[:maxResponseBytes]
		}
		if !retryableStatus(response.StatusCode) || attempt+1 == attempts {
			return body, response.StatusCode, nil
		}
		if err := c.Sleep(ctx, retryDelay(attempt, response.Header.Get("Retry-After"), c.Now())); err != nil {
			return nil, 0, err
		}
	}
	return nil, 0, errors.New("request attempts exhausted")
}

func (c *Client) requireToken(ctx context.Context) (*Token, error) {
	token, err := c.Store.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load OAuth token: %w", err)
	}
	if token == nil {
		return nil, errors.New("not authenticated; run `fitbitctl auth login`")
	}
	if token.Expired(c.Now()) {
		return c.refresh(ctx, token)
	}
	return token, nil
}

func (c *Client) refresh(ctx context.Context, stale *Token) (*Token, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	current, err := c.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	if current != nil && current.AccessToken != stale.AccessToken && !current.Expired(c.Now()) {
		return current, nil
	}
	if stale.RefreshToken == "" {
		return nil, errors.New("OAuth token cannot be refreshed; run `fitbitctl auth login`")
	}
	refreshed, err := c.OAuth.Refresh(ctx, stale.RefreshToken)
	if err != nil {
		return nil, fmt.Errorf("refresh OAuth token: %w", err)
	}
	if err := c.Store.Save(ctx, refreshed); err != nil {
		return nil, fmt.Errorf("save refreshed token: %w", err)
	}
	return refreshed, nil
}

func decodeAPIError(status int, body []byte) error {
	var envelope struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	message := envelope.Error.Message
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return &APIError{StatusCode: status, Status: envelope.Error.Status, Message: message, Body: append([]byte(nil), body...)}
}

func retryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status == 500 || status == 502 || status == 503 || status == 504
}

func retryDelay(attempt int, header string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(header); err == nil && seconds >= 0 {
		return min(time.Duration(seconds)*time.Second, 30*time.Second)
	}
	if when, err := http.ParseTime(header); err == nil && when.After(now) {
		return min(when.Sub(now), 30*time.Second)
	}
	delay := time.Second << attempt
	return min(delay, 30*time.Second)
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func formatGoogleDuration(duration time.Duration) string {
	seconds := duration / time.Second
	nanos := duration % time.Second
	if nanos == 0 {
		return fmt.Sprintf("%ds", seconds)
	}
	return fmt.Sprintf("%d.%09ds", seconds, nanos)
}

func civilDate(value time.Time) map[string]any {
	return map[string]any{"date": map[string]int{"year": value.Year(), "month": int(value.Month()), "day": value.Day()}}
}
