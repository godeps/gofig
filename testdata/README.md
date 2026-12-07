# Test data

The GoFIG runtime does not load these files. The repository includes small fixtures, licensed fonts and their notices so a normal checkout can run ordinary tests. No Git LFS is needed.

- `fixtures/*.fig`: small Gold Preview, component-slot, variable-override and path-text fixtures.
- `fixtures/clipboard/`: FigJam and vector clipboard fixtures.
- `fonts/`: test fonts with their upstream license notices.
- `connectors/`: connector routing fixtures.

Material 3 and Nuxt UI are optional large parity inputs and are not tracked. To run the full parity suite, place your authorized copies at `testdata/fixtures/material3.fig` and `testdata/fixtures/nuxtui.fig`, then run:

```sh
(cd testdata && sha256sum -c LARGE_FIXTURES_SHA256SUMS)
GOFIG_TEST_REQUIRE_LARGE_FIXTURES=1 go test ./...
```

Missing optional fixtures are reported as skips in ordinary runs; bundled inputs remain mandatory. Use the same environment variable with native tests to require the two large inputs.
