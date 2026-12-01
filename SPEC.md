# fitbitctl specification

Status: implementation target, researched 2026-08-01.

## Purpose

`fitbitctl` is a read-first Go CLI for humans and software agents. It retrieves
health and fitness data synchronized by Fitbit devices and Google Pixel
Watches through the Google Health API v4.

The legacy Fitbit Web API is not an implementation target. Google will turn it
down in September 2026. Google Health API v4 uses different endpoints, Google
OAuth 2.0, restricted scopes, and mandatory user re-consent; legacy Fitbit
access and refresh tokens cannot be migrated.

## Product principles

- One binary with no runtime dependency other than network access and a browser
  for the optional interactive login flow.
- Read-only OAuth scopes by default; never request write access implicitly.
- Human-readable output by default and stable JSON for agents.
- Data on stdout only. Prompts, hints, diagnostics, and errors go to stderr.
- `--json` and `--no-input` must never prompt or open a browser.
- Tokens are stored outside the repository with private permissions and atomic
  replacement. Access and refresh tokens are hidden unless explicitly requested.
- API responses stay lossless: data points are represented as JSON rather than
  narrowed Go structs while Google Health is still evolving.
- HTTP calls honor context cancellation and retry rate limits and transient
  server failures with bounded exponential backoff.

## Configuration

Configuration precedence is CLI flag, environment, `.env`, default.

| Setting | Environment variable | Default |
| --- | --- | --- |
| OAuth client ID | `FITBITCTL_CLIENT_ID` | required for login |
| OAuth client secret | `FITBITCTL_CLIENT_SECRET` | required for login/refresh |
| OAuth redirect URI | `FITBITCTL_REDIRECT_URI` | `http://localhost:8089/callback` |
| Token path | `FITBITCTL_TOKEN_PATH` | OS user config directory |
| API base URL | hidden test flag | `https://health.googleapis.com` |

The Google Cloud project must enable Google Health API v4, configure the OAuth
consent screen, register the exact redirect URI, add test users while the app is
in testing, and enable every requested scope.

## OAuth

Default read scopes:

- `googlehealth.activity_and_fitness.readonly`
- `googlehealth.ecg.readonly`
- `googlehealth.health_metrics_and_measurements.readonly`
- `googlehealth.irn.readonly`
- `googlehealth.location.readonly`
- `googlehealth.nutrition.readonly`
- `googlehealth.profile.readonly`
- `googlehealth.settings.readonly`
- `googlehealth.sleep.readonly`

Users can select a smaller comma-separated scope set at login. The authorization
request uses PKCE, a random state value, `access_type=offline`,
`include_granted_scopes=true`, and explicit consent. The interactive login starts
a loopback callback server and can open the system browser. A headless flow can
print the URL and exchange a returned code or callback URL.

## Command surface

```text
fitbitctl [--json] [--compact] [--fields=...] [--no-input] COMMAND

auth url|login|status|refresh|logout
account identity|profile|settings|irn-profile
device list|get
data types
data describe TYPE
data list TYPE [--start ...] [--end ...] [--filter ...] [--page-size ...]
                    [--page-token ...] [--all-pages]
data get TYPE ID
data reconcile TYPE [list flags]
data rollup TYPE --start ... --end ... [--window 1h] [--all-pages]
data daily-rollup TYPE --start YYYY-MM-DD --end YYYY-MM-DD
exercise export-tcx ID [--output FILE] [--partial-data]
version
```

`TYPE` selects an ID from the CLI's read catalog. `data types` prints the
locally versioned catalog, record shape, supported operations, and required
read scope. `--filter` is an escape hatch for the API's AIP-160 filter
syntax. `--start` and `--end` build the correct physical-time, civil-time, daily,
ECG, or sleep filter for the selected type. An end without a start is invalid.

Pagination is explicit by default. `--all-pages` follows `nextPageToken` and
emits one combined response. Page size is capped at 10,000, except `exercise`
and `sleep`, which are capped at 25 by the API.

## Output and errors

- Human mode uses compact key/value summaries for singleton resources and a
  tabular overview for catalogs and device lists. Health data is pretty-printed
  JSON because its union schema varies by type.
- JSON mode preserves API field names. `--compact` removes indentation.
- `--fields` implies JSON and projects top-level response fields. Unknown fields
  fail rather than silently producing empty output.
- Machine-readable errors use
  `{ "error": { "code", "message", "hint", "status" } }`.

Exit codes: `0` success, `1` runtime/API failure, `2` usage/configuration,
`3` authentication required or rejected, `4` not found.

## Stable v4 read coverage

The CLI targets personal exports from stable Google Health API v4. The
following endpoint comparison was checked on 2026-12-01.
[Google Health REST reference](https://developers.google.com/health/reference/rest)

| Area | Supported v4 reads |
| --- | --- |
| Account | Identity, profile, settings, and irregular-rhythm enrollment (`getIdentity`, `getProfile`, `getSettings`, `getIrnProfile`) |
| Paired devices | List paired watches and trackers or get one device (`list`, `get`) |
| Data points | Raw and reconciled lists and lookup by ID for supported types (`list`, `reconcile`, `get`) |
| Aggregation | Physical and civil-day rollups for supported types (`rollUp`, `dailyRollUp`) |
| Exercise | TCX download (`exportExerciseTcx`) |

The personal export scope excludes:

- Account updates (`updateProfile` and `updateSettings`).
- Data point mutations (`create`, `patch`, and `batchDelete`).
- Project webhook administration. Both `projects.subscribers` and
  `projects.subscribers.subscriptions` are outside the CLI, including their
  `list` methods.

Google documents `menstrual-period`, `moods`, `ovulation-test`, and `symptoms`
under write-only OAuth scopes, outside the CLI's read catalog. The
`skin-temperature-sensors` read belongs to Google's `v4beta` preview.
[Google Health data types](https://developers.google.com/health/data-types) and
[Google Health release notes](https://developers.google.com/health/release-notes)

`data types` lists the reads supported by the installed version. Data
availability depends on device capabilities, account permissions, geography,
subscription, and mobile app sync.

## Quality bar

- Go packages are internal implementation details; the supported interface is
  the `fitbitctl` command.
- Unit tests cover parsing, config precedence, OAuth/PKCE, token persistence,
  pagination, filters, retries, error mapping, JSON projection, and CLI behavior.
- CI runs formatting checks, `go vet`, `go test -race`, and builds on Linux,
  macOS, and Windows.
- Documentation includes setup, agent contract, complete command examples,
  security caveats, and the September 2026 migration context.

## Primary references

- https://developers.google.com/health/about
- https://developers.google.com/health/setup
- https://developers.google.com/health/scopes
- https://developers.google.com/health/data-types
- https://developers.google.com/health/endpoints
- https://developers.google.com/health/reference/rest
- https://health.googleapis.com/$discovery/rest?version=v4
