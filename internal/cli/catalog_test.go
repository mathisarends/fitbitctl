package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestDataTypesJSONIncludesOperationDetails(t *testing.T) {
	stdout, stderr, exit := runCLI(t, "data", "types", "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("exit=%d stderr=%q", exit, stderr)
	}
	var result []googlehealth.DataType
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	types := make(map[string]googlehealth.DataType, len(result))
	for _, entry := range result {
		types[entry.ID] = entry
		for _, operation := range entry.Operations {
			detail := entry.OperationDetails[operation]
			if detail.Command == "" || len(detail.RequiredScopes) == 0 {
				t.Errorf("%s %s has incomplete details: %+v", entry.ID, operation, detail)
			}
		}
	}
	exercise := types["exercise"]
	export := exercise.OperationDetails["export-tcx"]
	if exercise.Scope != googlehealth.ScopeActivity || export.Command != "exercise export-tcx" ||
		!slices.Equal(export.RequiredScopes, []string{googlehealth.ScopeActivity, googlehealth.ScopeLocation}) {
		t.Errorf("exercise catalog entry = %+v", exercise)
	}
	for id, limit := range map[string]int{"heart-rate": 14, "steps": 90} {
		entry := types[id]
		if daily := entry.OperationDetails["daily-rollup"]; daily.MaxPageSize != limit || daily.MaxRangeDays != limit {
			t.Errorf("%s daily rollup = %+v", id, daily)
		}
		if physical := entry.OperationDetails["rollup"]; physical.MinWindowSeconds != 1 || physical.MaxPageSize != 10000 {
			t.Errorf("%s physical rollup = %+v", id, physical)
		}
	}
}

func TestDataDescribeUsesCatalogDetails(t *testing.T) {
	stdout, stderr, exit := runCLI(t, "data", "describe", "EXERCISE", "--json")
	if exit != 0 || stderr != "" {
		t.Fatalf("exit=%d stderr=%q", exit, stderr)
	}
	var result googlehealth.DataType
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	export := result.OperationDetails["export-tcx"]
	if result.ID != "exercise" || result.Kind != "session" || result.FilterName != "exercise" ||
		export.Command != "exercise export-tcx" ||
		!slices.Equal(export.RequiredScopes, []string{googlehealth.ScopeActivity, googlehealth.ScopeLocation}) {
		t.Errorf("exercise = %+v", result)
	}
	stdout, stderr, exit = runCLI(t, "data", "describe", "exercise")
	if exit != 0 || stderr != "" || !strings.Contains(stdout, "fitbitctl exercise export-tcx") ||
		!strings.Contains(stdout, "activity_and_fitness.readonly, location.readonly") {
		t.Errorf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	stdout, stderr, exit = runCLI(t, "data", "describe", "heart-rate")
	if exit != 0 || stderr != "" || !strings.Contains(stdout, "heart_rate") ||
		!strings.Contains(stdout, "max range days 14") || !strings.Contains(stdout, "min window seconds 1") {
		t.Errorf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	stdout, stderr, exit = runCLI(t, "--json", "data", "describe", "unknown")
	if exit != 2 || stdout != "" || !strings.Contains(stderr, `"code": "unknown_data_type"`) {
		t.Errorf("exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
}
