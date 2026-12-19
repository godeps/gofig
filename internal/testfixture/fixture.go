// Package testfixture locates optional large inputs for the test suite.
package testfixture

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Require returns path unchanged. Only the two deliberately unbundled fixtures
// may be absent, and a full parity run can require them explicitly.
func Require(t testing.TB, path string) string {
	t.Helper()
	switch filepath.Base(path) {
	case "material3.fig", "nuxtui.fig":
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			if os.Getenv("GOFIG_TEST_REQUIRE_LARGE_FIXTURES") == "1" {
				t.Fatalf("required large GoFIG test fixture is missing: %s", path)
			}
			t.Skipf("optional large GoFIG test fixture is missing: %s (see testdata/README.md)", path)
		} else if err != nil {
			t.Fatalf("stat GoFIG test fixture %s: %v", path, err)
		}
	}
	return path
}
