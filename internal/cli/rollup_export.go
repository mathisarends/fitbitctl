package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

const (
	exportManifestFile  = "manifest.json"
	exportLockFile      = ".fitbitctl-export.lock"
	exportTempPrefix    = ".fitbitctl-export-partial-"
	exportFormatVersion = 1
)

type dataExportCommand struct {
	Rollup      exportPhysicalRollupCommand `cmd:"" help:"Export physical rollups over a historical range."`
	DailyRollup exportDailyRollupCommand    `cmd:"" name:"daily-rollup" help:"Export civil-day rollups over a historical range."`
}

type rollupExportFlags struct {
	Type             string `arg:"" required:"" help:"Data type ID."`
	Start            string `required:"" help:"Inclusive range start."`
	End              string `required:"" help:"Exclusive range end."`
	Output           string `short:"o" required:"" type:"path" help:"Directory for numbered NDJSON files and the export manifest."`
	Resume           bool   `help:"Continue an export in the output directory using the same options."`
	PageSize         int    `help:"Maximum rollups per API page."`
	DataSourceFamily string `help:"Filter by source family." enum:"all-sources,google-wearables,google-sources,self-sources" default:"all-sources"`
}

type exportPhysicalRollupCommand struct {
	rollupExportFlags
	Window time.Duration `help:"Physical aggregation window." default:"1h"`
}

type exportDailyRollupCommand struct {
	rollupExportFlags
	WindowDays int `help:"Civil aggregation window in days." default:"1"`
}

type rollupExportRequest struct {
	Version          int                       `json:"version"`
	Operation        googlehealth.Operation    `json:"operation"`
	DataType         string                    `json:"dataType"`
	Start            time.Time                 `json:"start"`
	End              time.Time                 `json:"end"`
	RangeStep        string                    `json:"rangeStep"`
	Window           string                    `json:"window,omitempty"`
	WindowDays       int                       `json:"windowDays,omitempty"`
	PageSize         int                       `json:"pageSize"`
	DataSourceFamily googlehealth.SourceFamily `json:"dataSourceFamily"`
	APIURL           string                    `json:"apiUrl"`
}

type rollupExportOutput struct {
	Output          string `json:"output"`
	RangesCompleted int    `json:"rangesCompleted"`
}

type rollupRangeFetcher func(context.Context, *googlehealth.Client, time.Time, time.Time, string) (json.RawMessage, error)

func (command *exportPhysicalRollupCommand) Run(runtime *Runtime) error {
	request, dataType, limit, err := command.request(googlehealth.OpRollup, time.RFC3339)
	if err != nil {
		return err
	}
	options := googlehealth.PhysicalRollupOptions{
		Start: request.Start, End: exportRangeEnd(request.Start, request.End, limit),
		Window: command.Window, PageSize: request.PageSize, DataSourceFamily: request.DataSourceFamily,
	}
	if err := options.Validate(dataType); err != nil {
		return err
	}
	request.Window = command.Window.String()
	return command.runExport(runtime, request, limit, options.Window,
		func(ctx context.Context, client *googlehealth.Client, start, end time.Time, cursor string) (json.RawMessage, error) {
			page := options
			page.Start, page.End, page.PageToken = start, end, cursor
			return client.Rollup(ctx, request.DataType, page)
		})
}

func (command *exportDailyRollupCommand) Run(runtime *Runtime) error {
	request, dataType, limit, err := command.request(googlehealth.OpDailyRollup, time.DateOnly)
	if err != nil {
		return err
	}
	windowDays := command.WindowDays
	detail := dataType.OperationDetails[googlehealth.OpDailyRollup]
	if windowDays == 0 {
		windowDays = detail.MinWindowDays
	}
	options := googlehealth.DailyRollupOptions{
		Start: request.Start, End: exportRangeEnd(request.Start, request.End, limit),
		WindowDays: windowDays, PageSize: request.PageSize, DataSourceFamily: request.DataSourceFamily,
	}
	if err := options.Validate(dataType); err != nil {
		return err
	}
	request.WindowDays = windowDays
	// Any window larger than the limit can only be used for a single range.
	window := time.Duration(min(windowDays, detail.MaxRangeDays+1)) * 24 * time.Hour
	return command.runExport(runtime, request, limit, window,
		func(ctx context.Context, client *googlehealth.Client, start, end time.Time, cursor string) (json.RawMessage, error) {
			page := options
			page.Start, page.End, page.PageToken = start, end, cursor
			return client.DailyRollup(ctx, request.DataType, page)
		})
}

func (flags rollupExportFlags) request(operation googlehealth.Operation, layout string) (rollupExportRequest, googlehealth.DataType, time.Duration, error) {
	start, end, err := parseRange(flags.Start, flags.End, layout)
	if err != nil {
		return rollupExportRequest{}, googlehealth.DataType{}, 0,
			&commandError{Code: "invalid_range", Message: err.Error(), ExitCode: 2, Cause: err}
	}
	dataType, err := googlehealth.ValidateDataOperation(flags.Type, operation)
	if err != nil {
		return rollupExportRequest{}, googlehealth.DataType{}, 0, err
	}
	request := rollupExportRequest{
		Version: exportFormatVersion, Operation: operation, DataType: dataType.ID,
		Start: start.UTC(), End: end.UTC(), PageSize: flags.PageSize,
		DataSourceFamily: googlehealth.SourceFamily(flags.DataSourceFamily),
	}
	limit := time.Duration(dataType.OperationDetails[operation].MaxRangeDays) * 24 * time.Hour
	return request, dataType, limit, nil
}

func (flags rollupExportFlags) runExport(runtime *Runtime, request rollupExportRequest, limit, window time.Duration, fetch rollupRangeFetcher) error {
	chunk := limit
	if request.End.Sub(request.Start) > limit {
		chunk = limit - limit%window
		if chunk == 0 {
			return &commandError{Code: "invalid_window", ExitCode: 2,
				Message: "the aggregation window exceeds the API range limit and cannot be split"}
		}
	}
	if err := runtime.validateOutputFields(rollupExportOutput{}); err != nil {
		return err
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	request.APIURL = client.BaseURL
	request.RangeStep = chunk.String()
	if !flags.Resume {
		if err := os.MkdirAll(flags.Output, 0o700); err != nil {
			return fmt.Errorf("create export directory: %w", err)
		}
	}
	lock := flock.New(filepath.Join(flags.Output, exportLockFile), flock.SetPermissions(0o600))
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock export directory: %w", err)
	}
	if !locked {
		return errors.New("another rollup export is using the output directory")
	}
	defer func() { _ = lock.Close() }()

	if err := prepareExport(runtime.ctx, flags.Output, flags.Resume, request); err != nil {
		return err
	}
	var completed int
	for start := request.Start; start.Before(request.End); completed++ {
		if err := runtime.ctx.Err(); err != nil {
			return err
		}
		end := exportRangeEnd(start, request.End, chunk)
		path := filepath.Join(flags.Output, fmt.Sprintf("%06d.ndjson", completed+1))
		info, err := os.Lstat(path)
		switch {
		case err == nil && info.Mode().IsRegular():
			// A numbered file is published only after the entire range is durable.
		case errors.Is(err, os.ErrNotExist):
			err = publishExportFile(runtime.ctx, path, func(file io.Writer) error {
				writer := bufio.NewWriter(file)
				var record bytes.Buffer
				err := googlehealth.WalkRollupPoints(runtime.ctx,
					func(ctx context.Context, cursor string) (json.RawMessage, error) {
						return fetch(ctx, client, start, end, cursor)
					},
					func(point json.RawMessage) error {
						record.Reset()
						if err := json.Compact(&record, point); err != nil {
							return err
						}
						record.WriteByte('\n')
						_, err := writer.Write(record.Bytes())
						return err
					})
				if err != nil {
					return err
				}
				return writer.Flush()
			})
			if err != nil {
				return fmt.Errorf("export range %s to %s: %w", start.Format(time.RFC3339Nano), end.Format(time.RFC3339Nano), err)
			}
		case err != nil:
			return fmt.Errorf("check export file: %w", err)
		default:
			return fmt.Errorf("export file %q is not a regular file", path)
		}
		start = end
	}
	output := rollupExportOutput{Output: flags.Output, RangesCompleted: completed}
	return runtime.output(output, func() error {
		_, err := fmt.Fprintf(runtime.stdout, "Exported %d ranges to %s.\n", completed, flags.Output)
		return err
	})
}

func exportRangeEnd(start, end time.Time, length time.Duration) time.Time {
	if candidate := start.Add(length); candidate.Before(end) {
		return candidate
	}
	return end
}

func prepareExport(ctx context.Context, dir string, resume bool, request rollupExportRequest) error {
	manifest := filepath.Join(dir, exportManifestFile)
	if resume {
		raw, err := os.ReadFile(manifest)
		if err != nil {
			return fmt.Errorf("read export manifest: %w", err)
		}
		var saved rollupExportRequest
		if err := json.Unmarshal(raw, &saved); err != nil {
			return fmt.Errorf("decode export manifest: %w", err)
		}
		if request != saved {
			return &commandError{Code: "invalid_export_resume", ExitCode: 2,
				Message: "export options differ from the saved manifest"}
		}
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("inspect export directory: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() == exportManifestFile {
			return &commandError{Code: "export_exists", ExitCode: 2,
				Message: "the output directory already contains an export", Hint: "Pass --resume to continue it."}
		}
		if entry.Name() != exportLockFile && !strings.HasPrefix(entry.Name(), exportTempPrefix) {
			return &commandError{Code: "export_exists", ExitCode: 2,
				Message: "the output directory must be empty when starting an export"}
		}
	}
	if err := publishExportFile(ctx, manifest, func(file io.Writer) error {
		encoder := json.NewEncoder(file)
		encoder.SetIndent("", "  ")
		return encoder.Encode(request)
	}); err != nil {
		return fmt.Errorf("write export manifest: %w", err)
	}
	return nil
}

func publishExportFile(ctx context.Context, path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), exportTempPrefix)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	if err := write(file); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
