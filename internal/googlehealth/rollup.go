package googlehealth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"
)

type PhysicalRollupOptions struct {
	Start, End       time.Time
	Window           time.Duration
	PageSize         int
	PageToken        string
	DataSourceFamily SourceFamily
	AllPages         bool
}

type DailyRollupOptions struct {
	Start, End       time.Time
	WindowDays       int
	PageSize         int
	PageToken        string
	DataSourceFamily SourceFamily
	AllPages         bool
}

func (options PhysicalRollupOptions) Validate(dataType DataType) error {
	detail := dataType.OperationDetails[OpRollup]
	if err := validateRollupRange(dataType.ID, detail, options.Start, options.End, options.PageSize, options.DataSourceFamily); err != nil {
		return err
	}
	if options.Window < time.Duration(detail.MinWindowSeconds)*time.Second {
		return inputError("invalid_window", "physical rollup window must be at least %d second", detail.MinWindowSeconds)
	}
	return nil
}

func (options DailyRollupOptions) Validate(dataType DataType) error {
	detail := dataType.OperationDetails[OpDailyRollup]
	if err := validateRollupRange(dataType.ID, detail, civilDay(options.Start), civilDay(options.End), options.PageSize, options.DataSourceFamily); err != nil {
		return err
	}
	if options.WindowDays != 0 && options.WindowDays < detail.MinWindowDays {
		return inputError("invalid_window", "daily rollup window must be at least %d day", detail.MinWindowDays)
	}
	return nil
}

type physicalRollupRequest struct {
	Range      physicalRange `json:"range"`
	WindowSize string        `json:"windowSize"`
	rollupRequestOptions
}

type physicalRange struct {
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
}

type dailyRollupRequest struct {
	Range          civilRange `json:"range"`
	WindowSizeDays int        `json:"windowSizeDays"`
	rollupRequestOptions
}

type civilRange struct {
	Start civilDateTime `json:"start"`
	End   civilDateTime `json:"end"`
}

type civilDateTime struct {
	Date calendarDate `json:"date"`
}

type calendarDate struct {
	Year  int        `json:"year"`
	Month time.Month `json:"month"`
	Day   int        `json:"day"`
}

type rollupRequestOptions struct {
	PageSize         int    `json:"pageSize"`
	PageToken        string `json:"pageToken,omitempty"`
	DataSourceFamily string `json:"dataSourceFamily,omitempty"`
}

func (c *Client) Rollup(ctx context.Context, typeID string, options PhysicalRollupOptions) (json.RawMessage, error) {
	dataType, err := ValidateDataOperation(typeID, OpRollup)
	if err != nil {
		return nil, err
	}
	if err := options.Validate(dataType); err != nil {
		return nil, err
	}
	path := "/v4/users/me/dataTypes/" + url.PathEscape(dataType.ID) + "/dataPoints:rollUp"
	body := physicalRollupRequest{
		Range:                physicalRange{StartTime: options.Start.UTC(), EndTime: options.End.UTC()},
		WindowSize:           formatGoogleDuration(options.Window),
		rollupRequestOptions: rollupRequestOptions{PageSize: options.PageSize, DataSourceFamily: options.DataSourceFamily.resourceName()},
	}
	return c.postPages(ctx, path, options.PageToken, options.AllPages, func(cursor string) any {
		body.PageToken = cursor
		return body
	})
}

func (c *Client) DailyRollup(ctx context.Context, typeID string, options DailyRollupOptions) (json.RawMessage, error) {
	dataType, err := ValidateDataOperation(typeID, OpDailyRollup)
	if err != nil {
		return nil, err
	}
	if err := options.Validate(dataType); err != nil {
		return nil, err
	}
	windowDays := options.WindowDays
	if windowDays == 0 {
		windowDays = dataType.OperationDetails[OpDailyRollup].MinWindowDays
	}
	path := "/v4/users/me/dataTypes/" + url.PathEscape(dataType.ID) + "/dataPoints:dailyRollUp"
	body := dailyRollupRequest{
		Range:                civilRange{Start: civilDate(options.Start), End: civilDate(options.End)},
		WindowSizeDays:       windowDays,
		rollupRequestOptions: rollupRequestOptions{PageSize: options.PageSize, DataSourceFamily: options.DataSourceFamily.resourceName()},
	}
	return c.postPages(ctx, path, options.PageToken, options.AllPages, func(cursor string) any {
		body.PageToken = cursor
		return body
	})
}

// WalkRollupPoints visits all points in a single rollup range, one page at a time.
func WalkRollupPoints(ctx context.Context, fetch func(context.Context, string) (json.RawMessage, error), visit func(json.RawMessage) error) error {
	return walkPages(ctx, "", 0, fetch, func(page json.RawMessage) error {
		var response *struct {
			RollupDataPoints []json.RawMessage `json:"rollupDataPoints"`
		}
		if err := json.Unmarshal(page, &response); err != nil {
			return fmt.Errorf("decode rollup page: %w", err)
		}
		if response == nil {
			return fmt.Errorf("decode rollup page: expected a JSON object")
		}
		for _, point := range response.RollupDataPoints {
			if err := visit(point); err != nil {
				return err
			}
		}
		return nil
	})
}

func formatGoogleDuration(duration time.Duration) string {
	seconds := duration / time.Second
	nanos := duration % time.Second
	if nanos == 0 {
		return fmt.Sprintf("%ds", seconds)
	}
	return fmt.Sprintf("%d.%09ds", seconds, nanos)
}

func civilDate(value time.Time) civilDateTime {
	return civilDateTime{Date: calendarDate{Year: value.Year(), Month: value.Month(), Day: value.Day()}}
}
