package googlehealth

import (
	"fmt"
	"strings"
	"time"
)

func ValidateDataOperation(typeID string, operation Operation) (DataType, error) {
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

func (options ListOptions) Validate(dataType DataType, operation Operation) error {
	detail := dataType.OperationDetails[operation]
	if err := detail.validateSourceFamily(dataType.ID, options.DataSourceFamily); err != nil {
		return err
	}
	return validatePageSize(options.PageSize, detail.MaxPageSize)
}

func (detail DataOperation) validateSourceFamily(typeID string, family SourceFamily) error {
	if family == "" {
		return nil
	}
	if !detail.SupportsDataSourceFamily {
		return inputError("invalid_data_source_family", "%s %s does not support --data-source-family", detail.Command, typeID)
	}
	switch family {
	case AllSources, GoogleWearables, GoogleSources, SelfSources:
		return nil
	default:
		return inputError("invalid_data_source_family", "unknown data source family %q", family)
	}
}

func validateRollupRange(typeID string, detail DataOperation, start, end time.Time, pageSize int, family SourceFamily) error {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return inputError("invalid_range", "rollup requires an end after start")
	}
	maxRange := time.Duration(detail.MaxRangeDays) * 24 * time.Hour
	if end.Sub(start) > maxRange {
		return inputError("invalid_range", "range for %s exceeds API maximum of %d days", typeID, detail.MaxRangeDays)
	}
	if err := validatePageSize(pageSize, detail.MaxPageSize); err != nil {
		return err
	}
	return detail.validateSourceFamily(typeID, family)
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
