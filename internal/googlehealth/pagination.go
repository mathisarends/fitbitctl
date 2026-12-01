package googlehealth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const (
	maxPaginationPages = 1000
	maxPaginationBytes = 256 << 20
)

func (c *Client) getPages(ctx context.Context, path string, query url.Values, allPages bool) (json.RawMessage, error) {
	return c.collectPages(ctx, query.Get("pageToken"), allPages, func(ctx context.Context, cursor string) (json.RawMessage, error) {
		if cursor != "" {
			query.Set("pageToken", cursor)
		}
		return c.getJSON(ctx, path, query)
	})
}

func (c *Client) postPages(ctx context.Context, path, pageToken string, allPages bool, body func(cursor string) any) (json.RawMessage, error) {
	return c.collectPages(ctx, pageToken, allPages, func(ctx context.Context, cursor string) (json.RawMessage, error) {
		encoded, err := json.Marshal(body(cursor))
		if err != nil {
			return nil, err
		}
		return c.request(ctx, http.MethodPost, path, nil, encoded, "application/json")
	})
}

func (c *Client) collectPages(ctx context.Context, cursor string, allPages bool, fetch func(context.Context, string) (json.RawMessage, error)) (json.RawMessage, error) {
	if !allPages {
		return fetch(ctx, cursor)
	}
	ctx, cancel := c.requestContext(ctx)
	defer cancel()

	var pages []json.RawMessage
	totalBytes := 0
	err := walkPages(ctx, cursor, maxPaginationPages, fetch, func(page json.RawMessage) error {
		totalBytes += len(page)
		if totalBytes > maxPaginationBytes {
			return fmt.Errorf("Google Health pagination exceeds %d MiB", maxPaginationBytes>>20)
		}
		pages = append(pages, page)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return mergePages(pages)
}

func walkPages(ctx context.Context, cursor string, pageLimit int, fetch func(context.Context, string) (json.RawMessage, error), visit func(json.RawMessage) error) error {
	seen := map[string]bool{}
	for count := 0; pageLimit == 0 || count < pageLimit; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		seen[cursor] = true
		page, err := fetch(ctx, cursor)
		if err != nil {
			return err
		}
		cursor, err = nextPageToken(page)
		if err != nil {
			return err
		}
		if err := visit(page); err != nil {
			return err
		}
		if cursor == "" {
			return nil
		}
		if seen[cursor] {
			return errors.New("Google Health API repeated a pagination cursor")
		}
	}
	return fmt.Errorf("Google Health pagination exceeds %d pages", pageLimit)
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
	arrays := map[string][]json.RawMessage{}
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
			}
			if len(value) == 0 || value[0] != '[' {
				continue
			}
			if first, present := combined[key]; present && first[0] != '[' && string(first) != "null" {
				continue
			}
			var items []json.RawMessage
			if err := json.Unmarshal(value, &items); err != nil {
				return nil, err
			}
			if existing, present := arrays[key]; present {
				items = append(existing, items...)
			}
			arrays[key] = items
		}
	}
	for key, items := range arrays {
		encoded, err := json.Marshal(items)
		if err != nil {
			return nil, err
		}
		combined[key] = encoded
	}
	return json.Marshal(combined)
}
