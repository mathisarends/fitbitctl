package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

type dataTypesCommand struct{}

type dataDescribeCommand struct {
	Type string `arg:"" required:"" help:"Data type ID from data types."`
}

type listFlags struct {
	Start     string `help:"Inclusive start (YYYY-MM-DD or RFC3339)."`
	End       string `help:"Exclusive end (YYYY-MM-DD or RFC3339)."`
	Filter    string `help:"Raw AIP-160 filter; mutually exclusive with start/end."`
	PageSize  int    `help:"Maximum data points per page."`
	PageToken string `help:"Continue from this page token."`
	AllPages  bool   `help:"Follow all next-page tokens."`
}

type dataListCommand struct {
	Type             string  `arg:"" required:"" help:"Data type ID from data types."`
	DataSourceFamily *string `help:"Filter by source family (all-sources, google-wearables, google-sources, self-sources)." enum:"all-sources,google-wearables,google-sources,self-sources"`
	listFlags
}

type dataReconcileCommand struct {
	Type             string `arg:"" required:"" help:"Data type ID from data types."`
	DataSourceFamily string `help:"Filter by source family (all-sources, google-wearables, google-sources, self-sources)." enum:"all-sources,google-wearables,google-sources,self-sources" default:"all-sources"`
	listFlags
}

type dataGetCommand struct {
	Type string `arg:"" required:"" help:"Data type ID."`
	ID   string `arg:"" required:"" help:"Data point ID."`
}

type dataRollupCommand struct {
	Type             string        `arg:"" required:"" help:"Data type ID."`
	Start            string        `required:"" help:"Inclusive RFC3339 timestamp."`
	End              string        `required:"" help:"Exclusive RFC3339 timestamp."`
	Window           time.Duration `help:"Physical aggregation window." default:"1h"`
	PageSize         int           `help:"Maximum rollups per page."`
	PageToken        string        `help:"Continue from this page token."`
	DataSourceFamily string        `help:"Filter by source family (all-sources, google-wearables, google-sources, self-sources)." enum:"all-sources,google-wearables,google-sources,self-sources" default:"all-sources"`
	AllPages         bool          `help:"Follow all next-page tokens."`
}

type dataDailyRollupCommand struct {
	Type             string `arg:"" required:"" help:"Data type ID."`
	Start            string `required:"" help:"Inclusive civil date (YYYY-MM-DD)."`
	End              string `required:"" help:"Exclusive civil date (YYYY-MM-DD)."`
	WindowDays       int    `help:"Civil aggregation window in days." default:"1"`
	PageSize         int    `help:"Maximum rollups per page."`
	PageToken        string `help:"Continue from this page token."`
	DataSourceFamily string `help:"Filter by source family (all-sources, google-wearables, google-sources, self-sources)." enum:"all-sources,google-wearables,google-sources,self-sources" default:"all-sources"`
	AllPages         bool   `help:"Follow all next-page tokens."`
}

type exerciseExportTCXCommand struct {
	ID          string `arg:"" required:"" help:"Exercise data point ID."`
	Output      string `short:"o" help:"Write TCX to this file instead of stdout." type:"path"`
	PartialData bool   `help:"Return TCX even when GPS samples are unavailable."`
}

func (*exerciseExportTCXCommand) Help() string {
	return `Find a recorded exercise and use the final segment of its data point name as the ID.
To inspect the workout, run fitbitctl data get exercise ID.

    fitbitctl data list exercise
    fitbitctl exercise export-tcx ID --output activity.tcx`
}

func (*dataTypesCommand) Run(runtime *Runtime) error {
	return runtime.output(googlehealth.DataTypes, func() error {
		writer := tabwriter.NewWriter(runtime.stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(writer, "TYPE\tKIND\tOPERATIONS\tSCOPE")
		for _, dataType := range googlehealth.DataTypes {
			operations := make([]string, len(dataType.Operations))
			for index, operation := range dataType.Operations {
				operations[index] = string(operation)
			}
			_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\n", dataType.ID, dataType.Kind, strings.Join(operations, ","), scopeSuffix(dataType.Scope))
		}
		return writer.Flush()
	})
}

func (command *dataDescribeCommand) Run(runtime *Runtime) error {
	dataType, err := googlehealth.FindDataType(command.Type)
	if err != nil {
		return err
	}
	return runtime.output(dataType, func() error {
		writer := tabwriter.NewWriter(runtime.stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintf(writer, "Type\t%s\nKind\t%s\nFilter identifier\t%s\n\n", dataType.ID, dataType.Kind, dataType.FilterName)
		_, _ = fmt.Fprintln(writer, "OPERATION\tCOMMAND\tREQUIRED SCOPES\tLIMITS\tSOURCE FAMILY")
		for _, operation := range dataType.Operations {
			detail := dataType.OperationDetails[operation]
			scopes := make([]string, len(detail.RequiredScopes))
			for index, scope := range detail.RequiredScopes {
				scopes[index] = scopeSuffix(scope)
			}
			var limits []string
			for _, limit := range []struct {
				label string
				value int
			}{
				{"max page size", detail.MaxPageSize},
				{"max range days", detail.MaxRangeDays},
				{"min window seconds", detail.MinWindowSeconds},
				{"min window days", detail.MinWindowDays},
			} {
				if limit.value > 0 {
					limits = append(limits, fmt.Sprintf("%s %d", limit.label, limit.value))
				}
			}
			if len(limits) == 0 {
				limits = append(limits, "-")
			}
			sourceFamily := "no"
			if detail.SupportsDataSourceFamily {
				sourceFamily = "yes"
			}
			_, _ = fmt.Fprintf(writer, "%s\tfitbitctl %s\t%s\t%s\t%s\n", operation, detail.Command, strings.Join(scopes, ", "), strings.Join(limits, ", "), sourceFamily)
		}
		return writer.Flush()
	})
}

func (command *dataListCommand) Run(runtime *Runtime) error {
	var family googlehealth.SourceFamily
	if command.DataSourceFamily != nil {
		family = googlehealth.SourceFamily(*command.DataSourceFamily)
	}
	return runDataList(runtime, command.Type, googlehealth.OpList, family, command.listFlags)
}

func (command *dataReconcileCommand) Run(runtime *Runtime) error {
	return runDataList(runtime, command.Type, googlehealth.OpReconcile, googlehealth.SourceFamily(command.DataSourceFamily), command.listFlags)
}

func runDataList(runtime *Runtime, typeID string, operation googlehealth.Operation, dataSourceFamily googlehealth.SourceFamily, flags listFlags) error {
	dataType, err := googlehealth.ValidateDataOperation(typeID, operation)
	if err != nil {
		return err
	}
	if flags.Filter != "" && (flags.Start != "" || flags.End != "") {
		return &commandError{Code: "usage", Message: "--filter is mutually exclusive with --start and --end", ExitCode: 2}
	}
	filter := flags.Filter
	if filter == "" {
		filter, err = googlehealth.BuildTimeFilter(dataType, flags.Start, flags.End)
		if err != nil {
			return &commandError{Code: "invalid_filter", Message: err.Error(), ExitCode: 2, Cause: err}
		}
	}
	options := googlehealth.ListOptions{
		Filter: filter, PageSize: flags.PageSize, PageToken: flags.PageToken,
		DataSourceFamily: dataSourceFamily, AllPages: flags.AllPages,
	}
	if err := options.Validate(dataType, operation); err != nil {
		return err
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := client.ListData(runtime.ctx, dataType.ID, operation, options)
	if err != nil {
		return err
	}
	return runtime.output(raw, func() error { return writePrettyJSON(runtime.stdout, raw) }, "dataPoints", "nextPageToken")
}

func (command *dataGetCommand) Run(runtime *Runtime) error {
	if _, err := googlehealth.ValidateDataOperation(command.Type, googlehealth.OpGet); err != nil {
		return err
	}
	if err := googlehealth.ValidateDataPointID(command.ID); err != nil {
		return err
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := client.GetData(runtime.ctx, command.Type, command.ID)
	if err != nil {
		return err
	}
	// Google uses the lower camel-case data type ID for its union member.
	parts := strings.Split(strings.ToLower(strings.TrimSpace(command.Type)), "-")
	for index := 1; index < len(parts); index++ {
		part := parts[index]
		parts[index] = strings.ToUpper(part[:1]) + part[1:]
	}
	return runtime.output(raw, func() error { return writePrettyJSON(runtime.stdout, raw) }, "name", "dataSource", strings.Join(parts, ""))
}

func (command *dataRollupCommand) Run(runtime *Runtime) error {
	start, end, err := parseRange(command.Start, command.End, time.RFC3339)
	if err != nil {
		return &commandError{Code: "invalid_range", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	options := googlehealth.PhysicalRollupOptions{
		Start: start, End: end, Window: command.Window, PageSize: command.PageSize,
		PageToken:        command.PageToken,
		DataSourceFamily: googlehealth.SourceFamily(command.DataSourceFamily), AllPages: command.AllPages,
	}
	dataType, err := googlehealth.ValidateDataOperation(command.Type, googlehealth.OpRollup)
	if err != nil {
		return err
	}
	if err := options.Validate(dataType); err != nil {
		return err
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := client.Rollup(runtime.ctx, dataType.ID, options)
	if err != nil {
		return err
	}
	return runtime.output(raw, func() error { return writePrettyJSON(runtime.stdout, raw) }, "rollupDataPoints", "nextPageToken")
}

func (command *dataDailyRollupCommand) Run(runtime *Runtime) error {
	start, end, err := parseRange(command.Start, command.End, time.DateOnly)
	if err != nil {
		return &commandError{Code: "invalid_range", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	options := googlehealth.DailyRollupOptions{
		Start: start, End: end, WindowDays: command.WindowDays, PageSize: command.PageSize,
		PageToken:        command.PageToken,
		DataSourceFamily: googlehealth.SourceFamily(command.DataSourceFamily), AllPages: command.AllPages,
	}
	dataType, err := googlehealth.ValidateDataOperation(command.Type, googlehealth.OpDailyRollup)
	if err != nil {
		return err
	}
	if err := options.Validate(dataType); err != nil {
		return err
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := client.DailyRollup(runtime.ctx, dataType.ID, options)
	if err != nil {
		return err
	}
	return runtime.output(raw, func() error { return writePrettyJSON(runtime.stdout, raw) }, "rollupDataPoints", "nextPageToken")
}

func (command *exerciseExportTCXCommand) Run(runtime *Runtime) error {
	if runtime.root.Fields != "" {
		return &commandError{Code: "usage", Message: "--fields cannot be used with TCX output", ExitCode: 2}
	}
	if runtime.root.JSON && command.Output == "" {
		return &commandError{Code: "usage", Message: "--json requires --output for TCX export", Hint: "Pass --output and JSON will describe the written file.", ExitCode: 2}
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	data, err := client.ExportExerciseTCX(runtime.ctx, command.ID, command.PartialData)
	if err != nil {
		return err
	}
	if command.Output != "" {
		if err := os.WriteFile(command.Output, data, 0o600); err != nil {
			return fmt.Errorf("write TCX file: %w", err)
		}
		return runtime.output(map[string]any{"output": command.Output, "bytes": len(data)}, func() error {
			_, err := fmt.Fprintf(runtime.stdout, "Wrote %d bytes to %s.\n", len(data), command.Output)
			return err
		})
	}
	_, err = runtime.stdout.Write(data)
	return err
}

func parseRange(startValue, endValue, layout string) (time.Time, time.Time, error) {
	start, err := time.Parse(layout, startValue)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid start %q: expected %s", startValue, layout)
	}
	end, err := time.Parse(layout, endValue)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid end %q: expected %s", endValue, layout)
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, errors.New("end must be after start")
	}
	return start, end, nil
}

func scopeSuffix(scope string) string {
	return strings.TrimPrefix(scope, "https://www.googleapis.com/auth/googlehealth.")
}
