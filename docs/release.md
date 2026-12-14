# Release process

1. Run `gofmt`, `go vet ./...`, `go test ./...`, `go test -race ./...`, `CGO_ENABLED=0 go build ./...` and `go mod verify`.
2. On Linux amd64 and arm64, build and test the native renderer using `scripts/build-native.py`; record Skia/Yoga archive hashes and compiler versions.
3. Run the external-consumer smoke test: `go get github.com/godeps/gofig@<tag>`, open and edit a real FIG, save to a new file, reopen, generate a prepared bundle and exercise a remote mTLS canvas session.
4. Verify bundled checksums with `(cd testdata && sha256sum -c SHA256SUMS)`. Verify external large fixtures as described in [testdata/README.md](../testdata/README.md), and run parity checks with `GOFIG_TEST_REQUIRE_LARGE_FIXTURES=1`.
5. Compare representative FIG fixtures and PNG outputs. Record module/API changes separately from `parserVersion` changes.
6. Tag the module with Go semantic versioning (`v0.x.y` until the public API is stable). Publish release notes, checksums, native platform support and third-party notices.

Never retag an existing version. A prepared-bundle semantic change requires a parser-version bump and new content-addressed artifacts; an SDK-only change does not.

For a staged 0.x release explicitly approved by the maintainer, document the actual tested commits and outstanding gates in release notes, leave the parent issue open, and do not claim complete acceptance. See the [performance handbook](performance/README.md).

## Pure Go CLI distribution

From a clean checkout of the final tag, build the six pure Go CLI archives:

```sh
python3 scripts/release-cli.py --version v0.1.13 --output /absolute/path/release
```

The output directory must be empty. The script verifies modules and the
exact tag, builds Linux/macOS/Windows amd64 and arm64, and packages the
binary, repository notices, Go runtime notices and licenses of imported Go
modules. No test fixtures or font files are included. Verify SHA256SUMS
before distribution. Cross-build results do not imply platform runtime
acceptance; record each real-platform smoke separately.

## Maintainer-selected local execution

The maintainer requested MyServer-only validation on 2026-12-14. Do not
create or run hosted Actions for this release. Run ordinary and native
suites, fixture verification, race tests, release archive builds and
consumer checks on the authorized local host. A platform without an
available local runtime is marked not tested; cross compilation is
build-only. Official Figma editor evidence cannot be replaced by opening
a file in GoFig. Local-only execution does not change measured performance
targets or imply arbitrary feature compatibility.

For the costly ordinary (non-native-tagged) race suite, use the local
runner with required large fixtures:

```sh
python3 scripts/test-local-race.py --require-large-fixtures \
  --output /absolute/path/to/empty-local-results
```

It compiles the prepare race test binary, enumerates all its Test names,
runs every other package and runs disjoint prepare shards with independent
logs and timeouts. The plan and individual exit codes are retained.
`--plan-only` checks compilation and enumeration, but is not a test pass.
This does not run native-tagged race tests or imply any other platform
runtime has been verified.
