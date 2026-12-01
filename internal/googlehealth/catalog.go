package googlehealth

import (
	"sort"
	"strings"
)

const scopePrefix = "https://www.googleapis.com/auth/googlehealth."

const (
	ScopeActivity  = scopePrefix + "activity_and_fitness.readonly"
	ScopeECG       = scopePrefix + "ecg.readonly"
	ScopeHealth    = scopePrefix + "health_metrics_and_measurements.readonly"
	ScopeIRN       = scopePrefix + "irn.readonly"
	ScopeLocation  = scopePrefix + "location.readonly"
	ScopeNutrition = scopePrefix + "nutrition.readonly"
	ScopeProfile   = scopePrefix + "profile.readonly"
	ScopeSettings  = scopePrefix + "settings.readonly"
	ScopeSleep     = scopePrefix + "sleep.readonly"
)

var DefaultReadScopes = []string{
	ScopeActivity, ScopeECG, ScopeHealth, ScopeIRN, ScopeLocation,
	ScopeNutrition, ScopeProfile, ScopeSettings, ScopeSleep,
}

type Operation string

const (
	OpList        Operation = "list"
	OpGet         Operation = "get"
	OpReconcile   Operation = "reconcile"
	OpRollup      Operation = "rollup"
	OpDailyRollup Operation = "daily-rollup"
	OpExportTCX   Operation = "export-tcx"
)

type RecordKind string

const (
	KindInterval RecordKind = "interval"
	KindSample   RecordKind = "sample"
	KindDaily    RecordKind = "daily"
	KindSession  RecordKind = "session"
	KindFood     RecordKind = "food"
)

type SourceFamily string

const (
	AllSources      SourceFamily = "all-sources"
	GoogleWearables SourceFamily = "google-wearables"
	GoogleSources   SourceFamily = "google-sources"
	SelfSources     SourceFamily = "self-sources"
)

func (family SourceFamily) resourceName() string {
	if family == "" {
		return ""
	}
	return "users/me/dataSourceFamilies/" + string(family)
}

// DataType describes a Google Health v4 union member and its supported reads.
type DataType struct {
	ID               string                      `json:"id"`
	FilterName       string                      `json:"filterName"`
	Kind             RecordKind                  `json:"kind"`
	Operations       []Operation                 `json:"operations"`
	Scope            string                      `json:"scope"`
	OperationDetails map[Operation]DataOperation `json:"operationDetails"`
}

type DataOperation struct {
	Command                  string   `json:"command"`
	RequiredScopes           []string `json:"requiredScopes"`
	MaxPageSize              int      `json:"maxPageSize,omitempty"`
	MaxRangeDays             int      `json:"maxRangeDays,omitempty"`
	MinWindowSeconds         int      `json:"minWindowSeconds,omitempty"`
	MinWindowDays            int      `json:"minWindowDays,omitempty"`
	SupportsDataSourceFamily bool     `json:"supportsDataSourceFamily"`
}

func dataType(id string, kind RecordKind, scope string, operations ...Operation) DataType {
	details := make(map[Operation]DataOperation, len(operations))
	for _, operation := range operations {
		details[operation] = dataOperation(id, kind, scope, operation)
	}
	return DataType{
		ID: id, FilterName: strings.ReplaceAll(id, "-", "_"), Kind: kind,
		Operations: operations, Scope: scope, OperationDetails: details,
	}
}

func dataOperation(id string, kind RecordKind, scope string, operation Operation) DataOperation {
	detail := DataOperation{Command: "data " + string(operation), RequiredScopes: []string{scope}}
	switch operation {
	case OpList, OpReconcile:
		detail.MaxPageSize = 10000
		detail.SupportsDataSourceFamily = operation == OpReconcile || (id != "sleep" && kind != KindFood)
		if id == "exercise" || id == "sleep" {
			detail.MaxPageSize = 25
		}
	case OpRollup, OpDailyRollup:
		detail.MaxRangeDays = 90
		detail.SupportsDataSourceFamily = true
		switch id {
		case "calories-in-heart-rate-zone", "heart-rate", "active-minutes", "total-calories":
			detail.MaxRangeDays = 14
		}
		if operation == OpRollup {
			detail.MaxPageSize = 10000
			detail.MinWindowSeconds = 1
		} else {
			detail.MaxPageSize = detail.MaxRangeDays
			detail.MinWindowDays = 1
		}
	case OpExportTCX:
		detail.Command = "exercise export-tcx"
		detail.RequiredScopes = append(detail.RequiredScopes, ScopeLocation)
	}
	return detail
}

// DataTypes describes supported reads using the v4 discovery revision 20260729
// as a baseline and Google's documentation for operation support.
var DataTypes = []DataType{
	dataType("active-energy-burned", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("active-minutes", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("active-zone-minutes", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("activity-level", KindInterval, ScopeActivity, OpList, OpReconcile),
	dataType("altitude", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("blood-glucose", KindSample, ScopeHealth, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
	dataType("body-fat", KindSample, ScopeHealth, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
	dataType("calories-in-heart-rate-zone", KindInterval, ScopeActivity, OpRollup, OpDailyRollup),
	dataType("core-body-temperature", KindSample, ScopeHealth, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
	dataType("daily-heart-rate-variability", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-heart-rate-zones", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-oxygen-saturation", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-respiratory-rate", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-resting-heart-rate", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-sleep-temperature-derivations", KindDaily, ScopeHealth, OpList, OpReconcile),
	dataType("daily-vo2-max", KindDaily, ScopeActivity, OpList, OpReconcile),
	dataType("distance", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("electrocardiogram", KindSession, ScopeECG, OpList),
	dataType("exercise", KindSession, ScopeActivity, OpList, OpGet, OpReconcile, OpExportTCX),
	dataType("floors", KindInterval, ScopeActivity, OpReconcile, OpRollup, OpDailyRollup),
	dataType("food", KindFood, ScopeNutrition, OpList, OpGet),
	dataType("food-measurement-unit", KindFood, ScopeNutrition, OpList, OpGet),
	dataType("heart-rate", KindSample, ScopeHealth, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("heart-rate-variability", KindSample, ScopeHealth, OpList, OpReconcile),
	dataType("height", KindSample, ScopeHealth, OpList, OpGet, OpReconcile),
	dataType("hydration-log", KindSession, ScopeNutrition, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
	dataType("irregular-rhythm-notification", KindSession, ScopeIRN, OpList),
	dataType("nutrition-log", KindSession, ScopeNutrition, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
	dataType("oxygen-saturation", KindSample, ScopeHealth, OpList, OpReconcile),
	dataType("respiratory-rate-sleep-summary", KindSample, ScopeHealth, OpList, OpReconcile),
	dataType("run-vo2-max", KindSample, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("sedentary-period", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("sleep", KindSession, ScopeSleep, OpList, OpGet, OpReconcile),
	dataType("steps", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("swim-lengths-data", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("time-in-heart-rate-zone", KindInterval, ScopeActivity, OpList, OpReconcile, OpRollup, OpDailyRollup),
	dataType("total-calories", KindInterval, ScopeActivity, OpRollup, OpDailyRollup),
	dataType("vo2-max", KindSample, ScopeActivity, OpList, OpReconcile),
	dataType("weight", KindSample, ScopeHealth, OpList, OpGet, OpReconcile, OpRollup, OpDailyRollup),
}

func FindDataType(id string) (DataType, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, item := range DataTypes {
		if item.ID == id {
			return item, nil
		}
	}
	valid := make([]string, len(DataTypes))
	for index, item := range DataTypes {
		valid[index] = item.ID
	}
	sort.Strings(valid)
	return DataType{}, inputError("unknown_data_type", "unknown data type %q (valid: %s)", id, strings.Join(valid, ", "))
}

func (d DataType) Supports(operation Operation) bool {
	_, supported := d.OperationDetails[operation]
	return supported
}
