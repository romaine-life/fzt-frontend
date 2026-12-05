package frontend

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A binary built against this module reports the fzt version go.mod requires as its
// engine version, read from the build with no -X flag. A test binary records no
// dependencies, so the test builds one.
func TestEngineVersionIsTheRequiredFzt(t *testing.T) {
	// A Go workspace builds fzt from its own checkout, which has no version: merge-queue
	// tests an fzt change that way, with this module as one of fzt's users.
	if work, err := exec.Command("go", "env", "GOWORK").Output(); err == nil && strings.TrimSpace(string(work)) != "" {
		t.Skipf("the workspace %s builds fzt from source, not the version go.mod requires", strings.TrimSpace(string(work)))
	}
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	// A replace builds fzt from a folder, which has no version either: the join's LOCAL
	// ONLY replace of fzt's join branch (ATT-55) until it was tagged.
	if regexp.MustCompile(`(?m)^\s*replace\s+forgejo\.romaine\.life/ordos/fzt\s+=>`).Match(mod) {
		t.Skip("go.mod replaces fzt with a folder, which builds with no version")
	}
	want := regexp.MustCompile(`(?m)^\s*(?:require\s+)?forgejo\.romaine\.life/ordos/fzt\s+(v\S+)`).FindSubmatch(mod)
	if want == nil {
		t.Fatal("go.mod requires no forgejo.romaine.life/ordos/fzt")
	}
	bin := filepath.Join(t.TempDir(), "engineversion.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "testdata/engineversion.go").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want[1]) {
		t.Fatalf("engine version %q, go.mod requires %s", got, want[1])
	}
}
