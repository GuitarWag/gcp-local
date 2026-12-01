package gcplocaltest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/GuitarWag/gcp-local/tests/go/testutil"
)

// All tests share the built binaries, so delete them after the last test.
func TestMain(m *testing.M) {
	code := m.Run()
	testutil.RemoveBinary()
	if fixtureBuildPath != "" {
		_ = os.RemoveAll(filepath.Dir(fixtureBuildPath))
	}
	if exprProbeDir != "" {
		_ = os.RemoveAll(exprProbeDir)
	}
	os.Exit(code)
}
