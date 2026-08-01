package googlehealth

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// BuildTimeFilter creates the documented AIP-160 time filter for a data type.
func BuildTimeFilter(dataType DataType, start, end string) (string, error) {
	start = strings.TrimSpace(start)
	end = strings.TrimSpace(end)
	if start == "" && end == "" {
		return "", nil
	}
	if start == "" {
		return "", errors.New("--end requires --start")
	}
	if dataType.Kind == "food" {
		return "", fmt.Errorf("data type %q does not support time filters", dataType.ID)
	}
	if dataType.ID == "electrocardiogram" && end != "" {
		return "", errors.New("electrocardiogram only supports a start-time filter")
	}
	if dataType.Kind == "daily" {
		startDate, err := normalizeDate(start)
		if err != nil {
			return "", fmt.Errorf("invalid start date: %w", err)
		}
		parts := []string{fmt.Sprintf(`%s.date >= %q`, dataType.FilterName, startDate)}
		if end != "" {
			endDate, err := normalizeDate(end)
			if err != nil {
				return "", fmt.Errorf("invalid end date: %w", err)
			}
			parts = append(parts, fmt.Sprintf(`%s.date < %q`, dataType.FilterName, endDate))
		}
		return strings.Join(parts, " AND "), nil
	}
	if dataType.Kind == "session" && dataType.ID != "sleep" && dataType.ID != "electrocardiogram" {
		startTime, err := normalizeCivilTime(start)
		if err != nil {
			return "", fmt.Errorf("invalid start time: %w", err)
		}
		field := dataType.FilterName + ".interval.civil_start_time"
		parts := []string{fmt.Sprintf(`%s >= %q`, field, startTime)}
		if end != "" {
			endTime, err := normalizeCivilTime(end)
			if err != nil {
				return "", fmt.Errorf("invalid end time: %w", err)
			}
			parts = append(parts, fmt.Sprintf(`%s < %q`, field, endTime))
		}
		return strings.Join(parts, " AND "), nil
	}
	startTime, err := normalizeTimestamp(start)
	if err != nil {
		return "", fmt.Errorf("invalid start time: %w", err)
	}
	field := dataType.FilterName + ".interval.start_time"
	if dataType.Kind == "sample" {
		field = dataType.FilterName + ".sample_time.physical_time"
	}
	if dataType.ID == "sleep" {
		field = "sleep.interval.end_time"
	}
	parts := []string{fmt.Sprintf(`%s >= %q`, field, startTime)}
	if end != "" {
		endTime, err := normalizeTimestamp(end)
		if err != nil {
			return "", fmt.Errorf("invalid end time: %w", err)
		}
		parts = append(parts, fmt.Sprintf(`%s < %q`, field, endTime))
	}
	return strings.Join(parts, " AND "), nil
}

func normalizeCivilTime(value string) (string, error) {
	if parsed, err := time.Parse(time.DateOnly, value); err == nil {
		return parsed.Format(time.DateOnly), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return "", errors.New("expected YYYY-MM-DD or RFC3339")
	}
	return parsed.Format("2006-01-02T15:04:05"), nil
}

func normalizeTimestamp(value string) (string, error) {
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.UTC().Format(time.RFC3339), nil
	}
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return "", errors.New("expected YYYY-MM-DD or RFC3339")
	}
	return parsed.UTC().Format(time.RFC3339), nil
}

func normalizeDate(value string) (string, error) {
	if parsed, err := time.Parse(time.DateOnly, value); err == nil {
		return parsed.Format(time.DateOnly), nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return "", errors.New("expected YYYY-MM-DD or RFC3339")
	}
	return parsed.Format(time.DateOnly), nil
}
