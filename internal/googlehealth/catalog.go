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

// DataType describes a Google Health v4 union member and its supported reads.
type DataType struct {
	ID               string                   `json:"id"`
	FilterName       string                   `json:"filterName"`
	Kind             string                   `json:"kind"`
	Operations       []string                 `json:"operations"`
	Scope            string                   `json:"scope"`
	OperationDetails map[string]DataOperation `json:"operationDetails"`
}

type DataOperation struct {
	Command          string   `json:"command"`
	RequiredScopes   []string `json:"requiredScopes"`
	MaxPageSize      int      `json:"maxPageSize,omitempty"`
	MaxRangeDays     int      `json:"maxRangeDays,omitempty"`
	MinWindowSeconds int      `json:"minWindowSeconds,omitempty"`
	MinWindowDays    int      `json:"minWindowDays,omitempty"`
}

func dataType(id, kind, scope string, operations ...string) DataType {
	details := make(map[string]DataOperation, len(operations))
	for _, operation := range operations {
		details[operation] = dataOperation(id, scope, operation)
	}
	return DataType{
		ID: id, FilterName: strings.ReplaceAll(id, "-", "_"), Kind: kind,
		Operations: operations, Scope: scope, OperationDetails: details,
	}
}

func dataOperation(id, scope, operation string) DataOperation {
	detail := DataOperation{Command: "data " + operation, RequiredScopes: []string{scope}}
	switch operation {
	case "list", "reconcile":
		detail.MaxPageSize = 10000
		if id == "exercise" || id == "sleep" {
			detail.MaxPageSize = 25
		}
	case "rollup", "daily-rollup":
		detail.MaxRangeDays = 90
		switch id {
		case "calories-in-heart-rate-zone", "heart-rate", "active-minutes", "total-calories":
			detail.MaxRangeDays = 14
		}
		if operation == "rollup" {
			detail.MaxPageSize = 10000
			detail.MinWindowSeconds = 1
		} else {
			detail.MaxPageSize = detail.MaxRangeDays
			detail.MinWindowDays = 1
		}
	case "export-tcx":
		detail.Command = "exercise export-tcx"
		detail.RequiredScopes = append(detail.RequiredScopes, ScopeLocation)
	}
	return detail
}

// DataTypes is pinned to Google Health discovery revision 20260729.
var DataTypes = []DataType{
	dataType("active-energy-burned", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("active-minutes", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("active-zone-minutes", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("activity-level", "interval", ScopeActivity, "list", "reconcile"),
	dataType("altitude", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("basal-energy-burned", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("blood-glucose", "sample", ScopeHealth, "list", "get", "reconcile", "rollup", "daily-rollup"),
	dataType("body-fat", "sample", ScopeHealth, "list", "get", "reconcile", "rollup", "daily-rollup"),
	dataType("calories-in-heart-rate-zone", "interval", ScopeActivity, "rollup", "daily-rollup"),
	dataType("core-body-temperature", "sample", ScopeHealth, "list", "get", "reconcile", "rollup", "daily-rollup"),
	dataType("daily-heart-rate-variability", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-heart-rate-zones", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-oxygen-saturation", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-respiratory-rate", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-resting-heart-rate", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-sleep-temperature-derivations", "daily", ScopeHealth, "list", "reconcile"),
	dataType("daily-vo2-max", "daily", ScopeActivity, "list", "reconcile"),
	dataType("distance", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("electrocardiogram", "session", ScopeECG, "list"),
	dataType("exercise", "session", ScopeActivity, "list", "get", "reconcile", "export-tcx"),
	dataType("floors", "interval", ScopeActivity, "reconcile", "rollup", "daily-rollup"),
	dataType("food", "food", ScopeNutrition, "list", "get"),
	dataType("food-measurement-unit", "food", ScopeNutrition, "list", "get"),
	dataType("heart-rate", "sample", ScopeHealth, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("heart-rate-variability", "sample", ScopeHealth, "list", "reconcile"),
	dataType("height", "sample", ScopeHealth, "list", "get", "reconcile"),
	dataType("hydration-log", "session", ScopeNutrition, "list", "get", "reconcile", "rollup", "daily-rollup"),
	dataType("irregular-rhythm-notification", "session", ScopeIRN, "list"),
	dataType("nutrition-log", "session", ScopeNutrition, "list", "get", "reconcile", "rollup", "daily-rollup"),
	dataType("oxygen-saturation", "sample", ScopeHealth, "list", "reconcile"),
	dataType("respiratory-rate-sleep-summary", "sample", ScopeHealth, "list", "reconcile"),
	dataType("run-vo2-max", "sample", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("sedentary-period", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("sleep", "session", ScopeSleep, "list", "get", "reconcile"),
	dataType("steps", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("swim-lengths-data", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("time-in-heart-rate-zone", "interval", ScopeActivity, "list", "reconcile", "rollup", "daily-rollup"),
	dataType("total-calories", "interval", ScopeActivity, "rollup", "daily-rollup"),
	dataType("vo2-max", "sample", ScopeActivity, "list", "reconcile"),
	dataType("weight", "sample", ScopeHealth, "list", "get", "reconcile", "rollup", "daily-rollup"),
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

func (d DataType) Supports(operation string) bool {
	for _, supported := range d.Operations {
		if supported == operation {
			return true
		}
	}
	return false
}
