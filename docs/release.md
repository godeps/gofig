# Release process

1. Run `gofmt`, `go vet ./...`, `go test ./...`, `go test -race ./...`, `CGO_ENABLED=0 go build ./...` and `go mod verify`.
2. On Linux amd64 and arm64, build and test the native renderer using `scripts/build-native.py`; record Skia/Yoga archive hashes and compiler versions.
3. Run the external-consumer smoke test: `GOPRIVATE=github.com/godeps/* go get github.com/godeps/gofig@<tag>`, open and edit a real FIG, save to a new file, reopen, generate a prepared bundle and exercise a remote mTLS canvas session.
4. Verify bundled checksums with `(cd testdata && sha256sum -c SHA256SUMS)`. Verify external large fixtures as described in [testdata/README.md](../testdata/README.md), and run parity checks with `GOFIG_TEST_REQUIRE_LARGE_FIXTURES=1`.
5. Compare representative FIG fixtures and PNG outputs. Record module/API changes separately from `parserVersion` changes.
6. Tag the module with Go semantic versioning (`v0.x.y` until the public API is stable). Publish release notes, checksums, native platform support and third-party notices.

Never retag an existing version. A prepared-bundle semantic change requires a parser-version bump and new content-addressed artifacts; an SDK-only change does not.

For a staged 0.x release explicitly approved by the maintainer, document the actual tested commits and outstanding gates in release notes, leave the parent issue open, and do not claim complete acceptance. See the [performance handbook](performance/README.md).
