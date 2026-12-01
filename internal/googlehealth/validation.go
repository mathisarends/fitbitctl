package googlehealth

import (
	"fmt"
	"strings"
	"time"
)

func ValidateDataOperation(typeID, operation string) (DataType, error) {
	dataType, err := FindDataType(typeID)
	if err != nil {
		return DataType{}, err
	}
	if !dataType.Supports(operation) {
		return DataType{}, inputError("unsupported_operation", "data type %q does not support %s", dataType.ID, operation)
	}
	return dataType, nil
}

func ValidateDataPointID(id string) error {
	if strings.TrimSpace(id) == "" {
		return inputError("invalid_id", "data point ID must not be empty")
	}
	return nil
}

func (options ListOptions) Validate(dataType DataType, operation string) error {
	if operation == "list" && options.DataSourceFamily != "" {
		switch dataType.ID {
		case "sleep", "food", "food-measurement-unit":
			return inputError("invalid_data_source_family", "data list %s does not support --data-source-family", dataType.ID)
		}
	}
	return validatePageSize(options.PageSize, dataType.OperationDetails[operation].MaxPageSize)
}

func (options RollupOptions) Validate(dataType DataType, operation string) error {
	start, end := options.bounds(operation)
	if options.Start.IsZero() || options.End.IsZero() || !end.After(start) {
		return inputError("invalid_range", "rollup requires an end after start")
	}
	detail := dataType.OperationDetails[operation]
	maxRange := time.Duration(detail.MaxRangeDays) * 24 * time.Hour
	if end.Sub(start) > maxRange {
		return inputError("invalid_range", "range for %s exceeds API maximum of %d days", dataType.ID, detail.MaxRangeDays)
	}
	if err := validatePageSize(options.PageSize, detail.MaxPageSize); err != nil {
		return err
	}
	if detail.MinWindowSeconds > 0 && options.Window < time.Duration(detail.MinWindowSeconds)*time.Second {
		return inputError("invalid_window", "physical rollup window must be at least %d second", detail.MinWindowSeconds)
	}
	if detail.MinWindowDays > 0 && options.WindowDays != 0 && options.WindowDays < detail.MinWindowDays {
		return inputError("invalid_window", "daily rollup window must be at least %d day", detail.MinWindowDays)
	}
	return nil
}

func (options RollupOptions) bounds(operation string) (start, end time.Time) {
	if operation == "daily-rollup" {
		return civilDay(options.Start), civilDay(options.End)
	}
	return options.Start, options.End
}

func validatePageSize(size, limit int) error {
	if size < 0 || size > limit {
		return inputError("invalid_page_size", "page size must be between 0 and %d", limit)
	}
	return nil
}

func inputError(code, format string, args ...any) error {
	return &InputError{Code: code, Message: fmt.Sprintf(format, args...)}
}
