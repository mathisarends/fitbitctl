package googlehealth

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const civilTimeLayout = "2006-01-02T15:04:05"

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
	if dataType.Kind == KindFood {
		return "", fmt.Errorf("data type %q does not support time filters", dataType.ID)
	}
	if dataType.ID == "electrocardiogram" && end != "" {
		return "", errors.New("electrocardiogram only supports a start-time filter")
	}
	field, layout := filterField(dataType)
	startTime, startLiteral, err := normalizeFilterTime(start, layout)
	if err != nil {
		return "", fmt.Errorf("invalid start: %w", err)
	}
	filter := fmt.Sprintf(`%s >= %q`, field, startLiteral)
	if end == "" {
		return filter, nil
	}
	endTime, endLiteral, err := normalizeFilterTime(end, layout)
	if err != nil {
		return "", fmt.Errorf("invalid end: %w", err)
	}
	if !endTime.After(startTime) {
		return "", errors.New("end must be after start in the filter's time field")
	}
	return fmt.Sprintf(`%s AND %s < %q`, filter, field, endLiteral), nil
}

func filterField(dataType DataType) (field, layout string) {
	switch {
	case dataType.Kind == KindDaily:
		return dataType.FilterName + ".date", time.DateOnly
	case dataType.ID == "sleep":
		return "sleep.interval.end_time", time.RFC3339Nano
	case dataType.Kind == KindSession && dataType.ID != "electrocardiogram":
		return dataType.FilterName + ".interval.civil_start_time", civilTimeLayout
	case dataType.Kind == KindSample:
		return dataType.FilterName + ".sample_time.physical_time", time.RFC3339Nano
	default:
		return dataType.FilterName + ".interval.start_time", time.RFC3339Nano
	}
}

func normalizeFilterTime(value, layout string) (time.Time, string, error) {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		parsed, err = time.Parse(time.DateOnly, value)
		if err != nil {
			return time.Time{}, "", errors.New("expected YYYY-MM-DD or RFC3339")
		}
		if layout == civilTimeLayout {
			layout = time.DateOnly
		}
	}
	switch layout {
	case time.DateOnly:
		parsed = civilDay(parsed)
	case civilTimeLayout:
		// Compare wall times at the same precision as the transmitted filter.
		parsed = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(), parsed.Second(), 0, time.UTC)
	default:
		parsed = parsed.UTC()
	}
	return parsed, parsed.Format(layout), nil
}

func civilDay(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.UTC)
}
