#!/usr/bin/env bash
set -euo pipefail

gofmt -w $(find cmd internal -name '*.go')