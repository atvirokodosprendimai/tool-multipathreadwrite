package adversarial

import (
	"os"
	"testing"
)

// A first caller's t.TempDir would disappear while later tests still use the binaries.
var binaryDir string

// TestMain clears MRW_SHOWN for the package: the mrw these tests build and run
// inherits this process's environment, and a developer's own MRW_SHOWN=off,
// which a host sets for a session (ADR-218), would make its reads licence-only
// and refuse the numbered plans the tests submit.
func TestMain(m *testing.M) {
	os.Unsetenv("MRW_SHOWN")
	var err error
	binaryDir, err = os.MkdirTemp("", "mrw-adv-")
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := os.RemoveAll(binaryDir); err != nil {
			panic(err)
		}
	}()
	m.Run()
}
