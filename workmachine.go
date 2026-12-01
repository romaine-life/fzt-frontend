package frontend

// A work machine (the EA Linux laptop, the work Mac) never reaches home services (AT-7), so
// it can't sign in to the tree API. Its menu is trees/profile-<PROFILE_NUM>-menu.json in
// romaine-life/at, read from the repo's private GitHub copy with the machine's own GitHub
// login, from the same checkout the shell's `at` reads (shell-config
// scripts/automate/automate.sh). Saving pushes the next version to the GitHub copy's main,
// which its forgejo-sync workflow brings to Forgejo. The home PCs run Windows; the work
// machines don't.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// workRemote is the tree store's GitHub copy; a variable so tests can point it elsewhere.
var workRemote = "https://github.com/romaine-life/at.git"

// workMachineTree is this machine's tree file when it is a work machine.
func workMachineTree() (string, bool) {
	n := strings.TrimSpace(os.Getenv("PROFILE_NUM"))
	if runtime.GOOS == "windows" || n == "" {
		return "", false
	}
	return "trees/profile-" + n + "-menu.json", true
}

// workStore is the checkout the shell's `at` keeps too.
func workStore() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		cache = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return filepath.Join(cache, "at-menu", "store")
}

type treeDoc struct {
	Version   int           `json:"version"`
	UpdatedAt string        `json:"updatedAt"`
	Tree      []interface{} `json:"tree"`
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// fetchWork reads the tree as GitHub's main has it now.
func fetchWork(tree string) (treeDoc, error) {
	var doc treeDoc
	store := workStore()
	if _, err := os.Stat(filepath.Join(store, ".git")); err != nil {
		if err := os.MkdirAll(filepath.Dir(store), 0o755); err != nil {
			return doc, err
		}
		if _, err := git(filepath.Dir(store), "clone", "-q", "--depth", "1", "--no-checkout", workRemote, store); err != nil {
			return doc, err
		}
	}
	if _, err := git(store, "fetch", "-q", "--depth", "1", "origin", "main"); err != nil {
		return doc, err
	}
	raw, err := git(store, "show", "FETCH_HEAD:"+tree)
	if err != nil {
		return doc, err
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return doc, fmt.Errorf("%s isn't a tree: %w", tree, err)
	}
	return doc, nil
}

// errStaleMenu is a save whose base isn't the version GitHub has.
var errStaleMenu = errors.New("conflict — sync first")

// saveWork pushes menu as the next version of the tree; baseVersion must be GitHub's.
func saveWork(tree string, menu []interface{}, baseVersion int) (int, error) {
	current, err := fetchWork(tree)
	if err != nil {
		return 0, err
	}
	if current.Version != baseVersion {
		return 0, errStaleMenu
	}
	doc := treeDoc{Version: current.Version + 1, UpdatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Tree: menu}
	var text bytes.Buffer
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return 0, err
	}
	store := workStore()
	name := strings.TrimSuffix(filepath.Base(tree), ".json")
	who := []string{"-c", "user.name=" + strings.TrimSuffix(name, "-menu") + " work machine", "-c", "user.email=" + strings.TrimSuffix(name, "-menu") + "@machine.romaine.life"}
	if _, err := git(store, "checkout", "-q", "-f", "-B", "menu-save", "FETCH_HEAD"); err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(store, tree), text.Bytes(), 0o644); err != nil {
		return 0, err
	}
	if _, err := git(store, append(who, "commit", "-q", "-m", fmt.Sprintf("Update %s to v%d", name, doc.Version), "--", tree)...); err != nil {
		return 0, err
	}
	if _, err := git(store, "push", "-q", "origin", "menu-save:main"); err != nil {
		// Main moved since the fetch: another save got there first.
		return 0, errStaleMenu
	}
	return doc.Version, nil
}

// writeMenuCache writes the menu and its version to the local cache.
func writeMenuCache(configDir string, menu []interface{}, version int) (int, int, error) {
	data, err := MenuToYAML(menu)
	if err != nil {
		return 0, 0, err
	}
	if err := os.WriteFile(filepath.Join(configDir, "menu-cache.yaml"), data, 0o644); err != nil {
		return 0, 0, fmt.Errorf("failed to write cache: %w", err)
	}
	os.WriteFile(filepath.Join(configDir, ".menu-version"), []byte(fmt.Sprintf("%d", version)), 0o644)
	return len(menu), version, nil
}
