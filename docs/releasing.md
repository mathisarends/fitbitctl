# Releasing

Releases are built by GoReleaser in GitHub Actions from signed or annotated
semantic-version tags.

## Before tagging

1. Ensure `main` is clean and CI is green.
2. Run `make fmt`, `make vet`, and `make test` locally.
3. Confirm the Google Health discovery revision and update the catalog if needed.
4. Review `SPEC.md`, `README.md`, and `docs/cli.md` for command changes.

## Publish

```sh
git tag -a v0.1.0 -m "fitbitctl v0.1.0"
git push origin v0.1.0
```

The release workflow creates archives for Windows, Linux, and macOS, attaches
checksums, and publishes a GitHub Release. It does not run on branch pushes.

If a release fails, fix the cause and publish a new tag. Do not move an existing
public tag after users may have downloaded its artifacts.

