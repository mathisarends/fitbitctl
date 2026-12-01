package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

type identityCommand struct{}
type profileCommand struct{}
type settingsCommand struct{}
type irnProfileCommand struct{}

type deviceListCommand struct {
	PageSize  int    `help:"Maximum devices to return (1-100)." default:"100"`
	PageToken string `help:"Continue from this page token."`
	AllPages  bool   `help:"Follow all next-page tokens." default:"true"`
}

type deviceGetCommand struct {
	ID string `arg:"" required:"" help:"Paired device ID."`
}

func (*identityCommand) Run(runtime *Runtime) error {
	return runResource(runtime, (*googlehealth.Client).Identity, "name", "legacyUserId", "healthUserId")
}

func (*profileCommand) Run(runtime *Runtime) error {
	return runResource(runtime, (*googlehealth.Client).Profile,
		"name", "age", "membershipStartDate", "userConfiguredWalkingStrideLengthMm", "userConfiguredRunningStrideLengthMm",
		"autoWalkingStrideLengthMm", "autoRunningStrideLengthMm")
}

func (*settingsCommand) Run(runtime *Runtime) error {
	return runResource(runtime, (*googlehealth.Client).Settings,
		"name", "timeZone", "utcOffset", "languageLocale", "foodLanguageCode", "distanceUnit", "glucoseUnit",
		"heightUnit", "swimUnit", "temperatureUnit", "waterUnit", "weightUnit", "autoStrideEnabled",
		"strideLengthWalkingType", "strideLengthRunningType")
}

func (*irnProfileCommand) Run(runtime *Runtime) error {
	return runResource(runtime, (*googlehealth.Client).IRNProfile, "name", "onboardingStatus", "enrollmentStatus", "updateTime")
}

func (command *deviceListCommand) Run(runtime *Runtime) error {
	if command.PageSize < 1 || command.PageSize > 100 {
		return &commandError{Code: "usage", Message: "device page size must be between 1 and 100", ExitCode: 2}
	}
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := client.ListDevices(runtime.ctx, googlehealth.ListOptions{PageSize: command.PageSize, PageToken: command.PageToken, AllPages: command.AllPages})
	if err != nil {
		return err
	}
	return runtime.output(raw, func() error { return writeDeviceTable(runtime, raw) }, "pairedDevices", "nextPageToken")
}

func (command *deviceGetCommand) Run(runtime *Runtime) error {
	return runResource(runtime, func(client *googlehealth.Client, ctx context.Context) (json.RawMessage, error) {
		return client.GetDevice(ctx, command.ID)
	}, "name", "deviceType", "batteryStatus", "batteryLevel", "lastSyncTime", "deviceVersion", "displayName", "macAddress", "features")
}

func runResource(runtime *Runtime, call func(*googlehealth.Client, context.Context) (json.RawMessage, error), fields ...string) error {
	client, err := runtime.client()
	if err != nil {
		return err
	}
	raw, err := call(client, runtime.ctx)
	if err != nil {
		return err
	}
	return runtime.output(raw, func() error { return writePrettyJSON(runtime.stdout, raw) }, fields...)
}

func writeDeviceTable(runtime *Runtime, raw json.RawMessage) error {
	var envelope struct {
		Devices []map[string]any `json:"pairedDevices"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return err
	}
	if len(envelope.Devices) == 0 {
		_, err := fmt.Fprintln(runtime.stdout, "No paired devices.")
		return err
	}
	writer := tabwriter.NewWriter(runtime.stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(writer, "NAME\tTYPE\tBATTERY\tLAST SYNC\tID")
	for _, device := range envelope.Devices {
		name := firstString(device, "displayName", "deviceVersion")
		kind := firstString(device, "deviceType")
		battery := firstString(device, "batteryLevel", "batteryStatus")
		syncTime := firstString(device, "lastSyncTime")
		id := resourceID(firstString(device, "name"))
		_, _ = fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\n", name, kind, battery, syncTime, id)
	}
	return writer.Flush()
}

func firstString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return fmt.Sprint(value)
		}
	}
	return "-"
}

func resourceID(name string) string {
	for index := len(name) - 1; index >= 0; index-- {
		if name[index] == '/' {
			return name[index+1:]
		}
	}
	return name
}
