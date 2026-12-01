package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/alecthomas/kong"
	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

const googleCloudConsoleURL = "https://console.cloud.google.com/apis/credentials"

var Version = "dev"

type commandTree struct {
	JSON         bool   `help:"Emit stable JSON on stdout."`
	Fields       string `help:"Comma-separated top-level fields to include; implies --json." placeholder:"FIELD,..."`
	Compact      bool   `help:"Emit compact rather than indented JSON."`
	NoInput      bool   `help:"Never prompt or open a browser."`
	EnvFile      string `help:"Path to a dotenv configuration file." default:".env" type:"path"`
	TokenPath    string `help:"Override the OAuth token file." type:"path"`
	ClientID     string `name:"client-id" help:"Override FITBITCTL_CLIENT_ID." hidden:""`
	ClientSecret string `name:"client-secret" help:"Override FITBITCTL_CLIENT_SECRET." hidden:""`
	RedirectURI  string `name:"redirect-uri" help:"Override FITBITCTL_REDIRECT_URI." hidden:""`
	APIURL       string `name:"api-url" help:"Override the Google Health API base URL." hidden:""`

	Auth     authCommand     `cmd:"" help:"Authorize and manage Google OAuth tokens."`
	Account  accountCommand  `cmd:"" help:"Inspect your Google Health account."`
	Device   deviceCommand   `cmd:"" help:"Inspect paired Fitbit and Pixel Watch devices."`
	Data     dataCommand     `cmd:"" help:"Read any Google Health data type."`
	Exercise exerciseCommand `cmd:"" help:"Export recorded exercises."`
	Version  versionCommand  `cmd:"" help:"Print version information."`
}

type authCommand struct {
	URL     authURLCommand     `cmd:"" help:"Create a PKCE session and print its authorization URL."`
	Login   authLoginCommand   `cmd:"" help:"Authorize interactively or exchange a callback/code."`
	Status  authStatusCommand  `cmd:"" help:"Inspect the saved token without exposing secrets."`
	Refresh authRefreshCommand `cmd:"" help:"Refresh and persist the saved token."`
	Logout  authLogoutCommand  `cmd:"" help:"Delete local OAuth credentials."`
}

type accountCommand struct {
	Identity   identityCommand   `cmd:"" help:"Get Google Health and legacy Fitbit user IDs."`
	Profile    profileCommand    `cmd:"" help:"Get the user profile."`
	Settings   settingsCommand   `cmd:"" help:"Get account and unit settings."`
	IRNProfile irnProfileCommand `cmd:"" name:"irn-profile" help:"Get irregular-rhythm-notification enrollment."`
}

type deviceCommand struct {
	List deviceListCommand `cmd:"" help:"List paired devices."`
	Get  deviceGetCommand  `cmd:"" help:"Get one paired device."`
}

type dataCommand struct {
	Types       dataTypesCommand       `cmd:"" help:"List supported data types and operations."`
	Describe    dataDescribeCommand    `cmd:"" help:"Show operations, scopes, limits, and source-family support for one data type."`
	List        dataListCommand        `cmd:"" help:"List raw data points."`
	Get         dataGetCommand         `cmd:"" help:"Get an identifiable data point."`
	Reconcile   dataReconcileCommand   `cmd:"" help:"List the reconciled stream."`
	Rollup      dataRollupCommand      `cmd:"" help:"Aggregate over physical time windows."`
	DailyRollup dataDailyRollupCommand `cmd:"" name:"daily-rollup" help:"Aggregate over civil-day windows."`
	Export      dataExportCommand      `cmd:"" help:"Export historical rollups to resumable NDJSON files."`
}

type exerciseCommand struct {
	ExportTCX exerciseExportTCXCommand `cmd:"" name:"export-tcx" help:"Download an exercise as TCX."`
}

type Runtime struct {
	ctx    context.Context
	root   *commandTree
	config googlehealth.Config
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		args = []string{"--help"}
	}
	if len(args) == 1 && args[0] == "--version" {
		_, _ = fmt.Fprintln(stdout, Version)
		return 0
	}
	var root commandTree
	parser, err := kong.New(
		&root,
		kong.Name("fitbitctl"),
		kong.Description("Google Health data from Fitbit and Pixel Watch — readable by humans, predictable for agents."),
		kong.UsageOnError(),
		kong.Writers(stdout, stderr),
		kong.Exit(func(code int) { panic(parserExit(code)) }),
	)
	if err != nil {
		return writeError(stderr, false, fmt.Errorf("build command tree: %w", err))
	}
	parsed, exited, err := parseArgs(parser, args)
	if exited >= 0 {
		return exited
	}
	if err != nil {
		return writeError(stderr, wantsJSON(args), &commandError{Code: "usage", Message: err.Error(), ExitCode: 2, Cause: err})
	}
	config, err := loadCommandConfig(parsed, &root)
	if err != nil {
		return writeError(stderr, root.JSON || root.Fields != "", &commandError{Code: "invalid_config", Message: err.Error(), ExitCode: 2, Cause: err})
	}
	runtime := &Runtime{ctx: ctx, root: &root, config: config, stdin: stdin, stdout: stdout, stderr: stderr}
	if err := parsed.Run(runtime); err != nil {
		return writeError(stderr, root.JSON || root.Fields != "", err)
	}
	return 0
}

type parserExit int

func parseArgs(parser *kong.Kong, args []string) (parsed *kong.Context, exitCode int, err error) {
	exitCode = -1
	defer func() {
		if recovered := recover(); recovered != nil {
			if requested, ok := recovered.(parserExit); ok {
				exitCode = int(requested)
				return
			}
			panic(recovered)
		}
	}()
	parsed, err = parser.Parse(args)
	return parsed, exitCode, err
}

func loadCommandConfig(parsed *kong.Context, root *commandTree) (googlehealth.Config, error) {
	explicitEnvFile := slices.ContainsFunc(parsed.Path, func(path *kong.Path) bool {
		return path.Flag != nil && path.Flag.Name == "env-file"
	})
	var config googlehealth.Config
	var err error
	if explicitEnvFile {
		config, err = googlehealth.LoadConfig(root.EnvFile)
	} else {
		switch parsed.Command() {
		case "data types", "data describe <type>", "version":
			return config, nil
		}
		config, err = googlehealth.LoadDefaultConfig()
	}
	if err != nil {
		return config, err
	}
	err = applyOverrides(&config, root)
	return config, err
}

func applyOverrides(config *googlehealth.Config, root *commandTree) error {
	if root.ClientID != "" {
		config.ClientID = root.ClientID
	}
	if root.ClientSecret != "" {
		config.ClientSecret = root.ClientSecret
	}
	if root.RedirectURI != "" {
		config.RedirectURI = root.RedirectURI
	}
	if root.TokenPath != "" {
		expanded, err := googlehealth.ExpandPath(root.TokenPath)
		if err != nil {
			return err
		}
		config.TokenPath = expanded
	}
	return nil
}

func (r *Runtime) requireClientID() error {
	if strings.TrimSpace(r.config.ClientID) == "" {
		return &commandError{Code: "missing_config", Message: "FITBITCTL_CLIENT_ID is not configured", Hint: "Create OAuth credentials at " + googleCloudConsoleURL + " and set FITBITCTL_CLIENT_ID.", ExitCode: 2}
	}
	return nil
}

func (r *Runtime) requireCredentials() error {
	if err := r.requireClientID(); err != nil {
		return err
	}
	if strings.TrimSpace(r.config.ClientSecret) == "" {
		return &commandError{Code: "missing_config", Message: "FITBITCTL_CLIENT_SECRET is not configured", Hint: "Set FITBITCTL_CLIENT_SECRET in the environment or .env file.", ExitCode: 2}
	}
	return nil
}

func (r *Runtime) oauthClient() (*googlehealth.OAuthClient, error) {
	if err := r.requireCredentials(); err != nil {
		return nil, err
	}
	return googlehealth.NewOAuthClient(r.config.ClientID, r.config.ClientSecret), nil
}

func (r *Runtime) client() (*googlehealth.Client, error) {
	oauth, err := r.oauthClient()
	if err != nil {
		return nil, err
	}
	client, err := googlehealth.NewClient(googlehealth.NewFileTokenStore(r.config.TokenPath), oauth)
	if err != nil {
		return nil, err
	}
	if r.root.APIURL != "" {
		client.BaseURL = strings.TrimRight(r.root.APIURL, "/")
	}
	return client, nil
}

func wantsJSON(args []string) bool {
	for _, argument := range args {
		if argument == "--json" || argument == "--fields" || strings.HasPrefix(argument, "--fields=") {
			return true
		}
	}
	return false
}

type versionCommand struct{}

func (versionCommand) Run(runtime *Runtime) error {
	return runtime.output(map[string]any{"version": Version}, func() error {
		_, err := fmt.Fprintln(runtime.stdout, Version)
		return err
	})
}
