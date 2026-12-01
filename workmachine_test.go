package frontend

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// workSetup is a stand-in GitHub copy holding profile-2's tree at version 4.
func workSetup(t *testing.T) (configDir, remote string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the home PCs sign in to the tree API")
	}
	root := t.TempDir()
	remote = filepath.Join(root, "at.git")
	run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	seed := filepath.Join(root, "seed")
	run(t, root, "clone", "-q", remote, seed)
	os.MkdirAll(filepath.Join(seed, "trees"), 0o755)
	os.WriteFile(filepath.Join(seed, "trees", "profile-2-menu.json"), []byte(`{"version":4,"updatedAt":"2026-11-25T00:00:00.000Z","tree":[{"name":"git"}]}`+"\n"), 0o644)
	run(t, seed, "add", ".")
	run(t, seed, "commit", "-q", "-m", "seed")
	run(t, seed, "push", "-q", "origin", "HEAD:main")
	old := workRemote
	workRemote = remote
	t.Cleanup(func() { workRemote = old })
	t.Setenv("PROFILE_NUM", "2")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	return t.TempDir(), remote
}

func TestAWorkMachineReadsItsMenuFromTheGitHubCopy(t *testing.T) {
	dir, _ := workSetup(t)
	n, version, err := SyncMenu(dir)
	if err != nil || n != 1 || version != 4 {
		t.Fatalf("n %d version %d err %v", n, version, err)
	}
	if cache, _ := os.ReadFile(filepath.Join(dir, "menu-cache.yaml")); !strings.Contains(string(cache), "git") {
		t.Fatal(string(cache))
	}
	if stale, err := CheckMenuStale(dir); err != nil || stale {
		t.Fatalf("stale %v err %v right after a sync", stale, err)
	}
}

func TestAWorkMachinePushesTheNextVersionOrIsRefused(t *testing.T) {
	dir, remote := workSetup(t)
	menu := []interface{}{map[string]interface{}{"name": "eks"}}
	if _, err := SaveMenu(dir, menu, 3); err == nil {
		t.Fatal("a stale base saved")
	}
	version, err := SaveMenu(dir, menu, 4)
	if err != nil || version != 5 {
		t.Fatalf("version %d err %v", version, err)
	}
	var doc treeDoc
	shown := run(t, remote, "show", "main:trees/profile-2-menu.json")
	if err := json.Unmarshal([]byte(shown), &doc); err != nil || doc.Version != 5 || len(doc.Tree) != 1 {
		t.Fatalf("GitHub's main has %s", shown)
	}
	if !strings.HasPrefix(shown, "{\n  \"version\": 5,\n  \"updatedAt\"") {
		t.Fatalf("not the API's layout: %s", shown)
	}
}

// Every test starts as a home machine; the work machine's tests set PROFILE_NUM.
func TestMain(m *testing.M) {
	os.Unsetenv("PROFILE_NUM")
	os.Exit(m.Run())
}
