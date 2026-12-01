# CLI reference

`fitbitctl` is designed for terminals, scripts, and autonomous agents. This
document defines its stable process-level contract.

See the specification for [stable v4 read coverage](../SPEC.md#stable-v4-read-coverage).

## Global flags

| Flag | Meaning |
| --- | --- |
| `--json` | Emit JSON to stdout and disable interactive login. |
| `--compact` | Emit single-line JSON instead of indented JSON. |
| `--fields=a,b` | Project top-level object fields; implies JSON. |
| `--no-input` | Never prompt or launch a browser. |
| `--env-file PATH` | Load configuration from a dotenv file (default `.env`). |
| `--token-path PATH` | Override the local OAuth token path. |

Global flags can appear before or after subcommands.

Command-line overrides take precedence over environment variables, which take
precedence over dotenv values. With no `--env-file`, account commands read
`.env` if it exists. The offline commands `data types`, `data describe`, and
`version` skip it. An explicit `--env-file` must point to a readable, valid file
even if it is named `.env`.

## Authentication commands

### `auth url`

Creates a random state value and PKCE verifier, saves them beside the token file
for 15 minutes, and prints the Google authorization URL.

```sh
fitbitctl --json auth url --scopes activity,health,sleep
```

Scope aliases are `activity`, `ecg`, `health`, `irn`, `location`, `nutrition`,
`profile`, `settings`, and `sleep`. Full Google scope URLs are also accepted.
Write scopes are intentionally rejected.

### `auth login`

Without `--code`, starts the configured loopback listener and waits up to five
minutes. `--open` launches the system browser. Without `--open`, copy the URL
printed to stderr into a browser.

`--timeout` sets the callback wait. The OAuth token exchange and refresh each
have a separate 30-second request deadline.

With `--code`, loads the pending session created by `auth url`, validates state
when a full callback URL is supplied, exchanges the code with its PKCE verifier,
and persists the token.

```sh
fitbitctl auth login --open
fitbitctl --json --no-input auth login --code 'https://localhost/callback?...'
```

### Token management

```sh
fitbitctl auth status
fitbitctl auth status --show-secrets
fitbitctl auth refresh
fitbitctl auth logout
```

`logout` deletes only the local token and pending authorization session. It does
not revoke the grant in the Google Account.

## Resource commands

```text
account identity         Google Health and legacy Fitbit user IDs
account profile          user-entered profile information
account settings         locale, timezone, units, and stride settings
account irn-profile      irregular-rhythm enrollment and sync status
device list              paired first-party watches and trackers
device get ID            one paired device
```

**Breaking change for scripts.** Insert `account` before each former root
command (`identity`, `profile`, `settings`, and `irn-profile`).

`device list` follows all pages by default. Use `--all-pages=false` to return
one page, or `--page-token` to start at a specific page.

## Data commands

`data types` is the authoritative local catalog. Every type has a record kind,
scope, filter identifier, and set of supported read operations. `data types
--json` also includes `operationDetails` with the CLI command path, required
OAuth scopes, any page, range, or window limits, and a
`supportsDataSourceFamily` boolean for each operation.

Use `fitbitctl data describe TYPE` to see these details for one type. Human
output abbreviates the common Google Health scope prefix. With `--json`, the
command returns one catalog object with full scope URLs. Both catalog commands
work offline.

### Raw and reconciled lists

```text
data list TYPE [--start VALUE] [--end VALUE] [--page-size N]
               [--page-token TOKEN] [--all-pages] [--data-source-family FAMILY]
data reconcile TYPE [same flags]
```

`--start` and `--end` generate the field appropriate to the type:

| Record kind | Filter field |
| --- | --- |
| interval | `<type>.interval.start_time` |
| sample | `<type>.sample_time.physical_time` |
| daily | `<type>.date` |
| session | `<type>.interval.civil_start_time` |
| sleep | `sleep.interval.end_time` |
| ECG | `electrocardiogram.interval.start_time` (start only) |

Endpoint type IDs use kebab case (`heart-rate`); filter identifiers use snake
case (`heart_rate`). Date-only physical values become UTC midnight. RFC3339
physical timestamps retain fractional seconds. Generated ranges require an end
strictly after the start in the field's clock or calendar.

`--filter` bypasses generated filters and accepts Google's raw AIP-160 syntax.
It is mutually exclusive with `--start` and `--end`.

`--data-source-family` selects which sources to read or reconcile. Raw lists
omit the parameter by default. For `sleep`, `food`, and `food-measurement-unit`,
raw lists reject any explicit family, including `all-sources`. Use
`data reconcile sleep` to filter sleep by source.

```sh
fitbitctl data list steps --data-source-family google-wearables
```

Page size is capped at 10,000. The Google API caps exercise and sleep pages at
25. Without `--all-pages`, `nextPageToken` is returned untouched.

### Get

`data get TYPE ID` is available only for identifiable types listed with the
`get` operation. The ID can be copied from the final segment of a data point's
`name` field.

### Basal energy

Google's [calories and energy guide](https://developers.google.com/health/data-types/calories#calculate-non-sedentary-calories-burned)
excludes `basal-energy-burned` as a queryable type. The CLI omits it from the
catalog. This comparison used the published v4 contract on 2026-12-01 and
[v4 discovery revision 20261123](https://health.googleapis.com/$discovery/rest?version=v4).

| Read | Status | Endpoint evidence |
| --- | --- | --- |
| List | Documented as unavailable | The [list reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/list) points to `DataPoint`, which still contains `basalEnergyBurned`. |
| Reconcile | Documented as unavailable | The [reconcile reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/reconcile) includes `basalEnergyBurned` in the response schema. |
| Physical rollup | Documented as unavailable | The [rollup reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/rollUp) has no basal energy result. |
| Daily rollup | Documented as unavailable | The [daily rollup reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/dailyRollUp) has no basal energy result. |

These are documentation findings. The live endpoint responses remain unverified.
To repeat the comparison, record the current v4 discovery `revision`, compare
the four response schemas and the [data-type operations table](https://developers.google.com/health/data-types),
and check the calories guide for an updated support statement.

### Rollups

```sh
fitbitctl data rollup steps \
  --start 2026-07-01T00:00:00Z --end 2026-07-02T00:00:00Z --window 15m

fitbitctl data daily-rollup steps \
  --start 2026-07-01 --end 2026-08-01 --window-days 1
```

Data lists, reconciled lists, and both rollups return one page by default.
When the API provides a `nextPageToken`, pass it to `--page-token` with the
same query arguments to resume. Use `--all-pages` to collect pages automatically.
Page traversal stops on a repeated token or at the 1,000-page or 256 MiB limit.
Google Health requests and all-pages traversal each have a two-minute deadline.

Lists, reconciliation, and both rollups accept these values for
`--data-source-family`. Reconciliation and both rollups default to `all-sources`.

- `all-sources` includes all available sources.
- `google-wearables` includes Fitbit tracker and Pixel Watch sources.
- `google-sources` includes all Google first-party sources.
- `self-sources` includes data written through the API by the current OAuth client.

See the [Google Health filter guide](https://developers.google.com/health/filters#filter-by-data-source-family).

The physical and daily rollup methods limit each aggregation range to 14 days
for `heart-rate`, `active-minutes`, `total-calories`, and
`calories-in-heart-rate-zone`, or 90 days for the other supported rollup types.
Those same values cap the daily rollup page size. Physical rollups accept up to
10,000 points per page and require a window of at least one second.
[Physical rollup reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/rollUp)
· [Daily rollup reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/dailyRollUp)

Raw lists and reconciliation follow their endpoint-specific filter and page size
rules. `--all-pages` follows cursors for a single list, reconciliation, or
aggregation range. Use a historical rollup export to split an aggregation range
that exceeds the rollup limit.
[List reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/list)
· [Reconcile reference](https://developers.google.com/health/reference/rest/v4/users.dataTypes.dataPoints/reconcile)

### Historical rollup exports

```sh
fitbitctl data export daily-rollup heart-rate \
  --start 2025-01-01 --end 2026-01-01 --output heart-rate-2025

fitbitctl data export rollup steps \
  --start 2025-01-01T00:00:00Z --end 2026-01-01T00:00:00Z --window 24h --output steps-2025
```

Each export takes an inclusive start and exclusive end. Daily exports use civil
dates and `--window-days` (default 1). Physical exports use RFC3339 timestamps
and `--window` (default `1h`). Both accept `--page-size` and
`--data-source-family`. The exporter splits at whole aggregation windows so
only the final bucket can be shortened by the requested end.

Start with a new or empty output directory. The exporter follows every cursor
for a range and writes one Google rollup data point per NDJSON line. It
publishes each file only after the range has finished and the file has been
synced. Read the numbered `*.ndjson` files in filename order.

After an interruption, repeat the command with the same options and Google
account and add `--resume`. The manifest identifies the export and the
numbered files mark completed ranges. The exporter retries any incomplete range
from its first page. With `--json`, stdout reports the output directory and the
total number of completed ranges.

### Exercise TCX

List recorded exercises with `fitbitctl data list exercise`. Use the final
segment of the selected data point's `name` as `ID`. To inspect the workout
before exporting it, run `fitbitctl data get exercise ID`.

```sh
fitbitctl data list exercise
fitbitctl exercise export-tcx ID --output activity.tcx
```

This endpoint requires both activity and location scopes. Without `--output`,
raw XML is written to stdout. JSON mode requires `--output` and reports the path
and byte count instead. Responses larger than 50 MiB fail before writing any TCX
bytes.

## Output contract

Human mode uses tables for catalogs and device lists, and pretty JSON where the
Google API's union schema makes a fixed table misleading. JSON mode preserves
Google's field names and number/string representation.

With `--fields`, a known optional field is emitted as `null` when absent.
For example, `device get ID --fields=batteryLevel` returns a null battery level
if Google omits that field.
For example, `data list steps --fields=dataPoints,nextPageToken` can use the
same projection on the first, final, and empty pages. A misspelled field still
produces an `invalid_fields` error.

stdout never contains prompts, errors, or login URLs. stderr never contains
successful command data. This separation is stable and safe for shell pipes.

## Error and exit contract

JSON errors are written to stderr:

```json
{
  "error": {
    "code": "invalid_argument",
    "message": "The filter is invalid.",
    "hint": "Optional recovery guidance.",
    "status": 400
  }
}
```

| Exit | Meaning |
| --- | --- |
| `0` | Success |
| `1` | Runtime, network, or API failure |
| `2` | Invalid command usage or missing configuration |
| `3` | Authentication/authorization required or rejected |
| `4` | Resource not found |

Google's API status string is lowercased for API error codes. CLI-generated
codes such as `missing_config`, `invalid_filter`, and `auth_required` remain
stable identifiers.

Local data validation reports codes such as `unknown_data_type`,
`unsupported_operation`, `invalid_page_size`, `invalid_range`, and
`invalid_window` before using OAuth credentials. Explicit and automatic token
refresh use `refresh_failed` for token endpoint failures. Rejected credentials
exit with 3. Transport and upstream failures exit with 1.
