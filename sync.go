package frontend

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"forgejo.romaine.life/ordos/fzt/core"
	"gopkg.in/yaml.v3"
)

const APIBase = "https://fzt-frontend.home.romaine.life/fzt"

// StripMetadata removes keys starting with "_" from bookmark objects recursively.
func StripMetadata(items []interface{}) []interface{} {
	var out []interface{}
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			out = append(out, item)
			continue
		}
		clean := make(map[string]interface{})
		for k, v := range m {
			if strings.HasPrefix(k, "_") {
				continue
			}
			if k == "children" {
				if children, ok := v.([]interface{}); ok {
					clean[k] = StripMetadata(children)
					continue
				}
			}
			clean[k] = v
		}
		out = append(out, clean)
	}
	return out
}

// FetchTree GETs a tree from the /fzt/tree/:id endpoint.
// Returns (tree, version, updatedAt, error).
func FetchTree(token, treeID string) ([]interface{}, int, string, error) {
	url := fmt.Sprintf("%s/tree/%s", APIBase, treeID)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, 0, "", fail("the menu request couldn't be made", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, "", fail("can't reach the menu service", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, 0, "", answered(resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, "", fail("the menu service's answer was cut short", err)
	}

	var result struct {
		Tree      []interface{} `json:"tree"`
		Version   int           `json:"version"`
		UpdatedAt *string       `json:"updatedAt"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, 0, "", fail("the menu service's answer was unreadable", err)
	}

	updatedAt := ""
	if result.UpdatedAt != nil {
		updatedAt = *result.UpdatedAt
	}
	return result.Tree, result.Version, updatedAt, nil
}

// SaveTree PUTs a tree to the /fzt/tree/:id endpoint.
// Returns the new version number, or an error.
func SaveTree(token, treeID string, tree []interface{}, baseVersion int) (int, error) {
	url := fmt.Sprintf("%s/tree/%s", APIBase, treeID)
	body := map[string]interface{}{
		"tree":        tree,
		"baseVersion": baseVersion,
	}
	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return 0, fail("the menu couldn't be sent", err)
	}

	req, err := http.NewRequest("PUT", url, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, fail("the menu request couldn't be made", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fail("can't reach the menu service", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, fail("the menu service's answer was cut short", err)
	}

	if resp.StatusCode != 200 {
		return 0, answered(resp.StatusCode)
	}

	var result struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return 0, fail("the menu service's answer was unreadable", err)
	}
	return result.Version, nil
}

// MenuTreeID returns the tree id for the caller's menu: "<sub>-menu".
// Personal trees use the "<identity>-<kind>" convention; shared trees
// are flat names (e.g. "google").
func MenuTreeID(sub string) string {
	return sub + "-menu"
}

// SyncMenu fetches the caller's menu tree from the API and writes the cache
// file as YAML. The tree id comes from the token's owner grant.
// Returns (item count, version number, error).
func SyncMenu(configDir string) (int, int, error) {
	if tree, ok := workMachineTree(); ok {
		doc, err := fetchWork(tree)
		if err != nil {
			return 0, 0, fail("the menu didn't sync", err)
		}
		return writeMenuCache(configDir, doc.Tree, doc.Version)
	}
	token, err := ReadAuthToken()
	if err != nil {
		return 0, 0, fail("the menu didn't sync", signInFailed(err))
	}
	sub, err := SubFromToken(token)
	if err != nil {
		return 0, 0, fail("the menu didn't sync", fail("this PC's sign-in doesn't say whose menu it is", err))
	}

	menu, version, _, err := FetchTree(token, MenuTreeID(sub))
	if err != nil {
		return 0, 0, fail("the menu didn't sync", err)
	}

	data, err := MenuToYAML(menu)
	if err != nil {
		return 0, 0, fail("the menu didn't sync", fail("the menu couldn't be saved on this PC", err))
	}

	cacheFile := filepath.Join(configDir, "menu-cache.yaml")
	if err := os.WriteFile(cacheFile, data, 0644); err != nil {
		return 0, 0, fail("the menu didn't sync", fail("the menu couldn't be saved on this PC", err))
	}

	versionFile := filepath.Join(configDir, ".menu-version")
	os.WriteFile(versionFile, []byte(fmt.Sprintf("%d", version)), 0644)

	return len(menu), version, nil
}

// SaveMenu PUTs the caller's menu tree and updates the local cache. The tree
// id comes from the token's owner grant. Returns the new version.
func SaveMenu(configDir string, menu []interface{}, baseVersion int) (int, error) {
	if tree, ok := workMachineTree(); ok {
		version, err := saveWork(tree, menu, baseVersion)
		if err != nil {
			return 0, fail("the menu wasn't saved", err)
		}
		writeMenuCache(configDir, menu, version)
		return version, nil
	}
	token, err := ReadAuthToken()
	if err != nil {
		return 0, fail("the menu wasn't saved", signInFailed(err))
	}
	sub, err := SubFromToken(token)
	if err != nil {
		return 0, fail("the menu wasn't saved", fail("this PC's sign-in doesn't say whose menu it is", err))
	}

	version, err := SaveTree(token, MenuTreeID(sub), menu, baseVersion)
	if err != nil {
		return 0, fail("the menu wasn't saved", err)
	}

	data, err := MenuToYAML(menu)
	if err != nil {
		return version, nil // saved to API but cache write failed — non-fatal
	}
	cacheFile := filepath.Join(configDir, "menu-cache.yaml")
	os.WriteFile(cacheFile, data, 0644)

	versionFile := filepath.Join(configDir, ".menu-version")
	os.WriteFile(versionFile, []byte(fmt.Sprintf("%d", version)), 0644)

	return version, nil
}

// MenuToYAML converts the API menu response (JSON objects) to YAML format
// compatible with fzt's LoadYAML, encoded by the same YAML library that reads it.
func MenuToYAML(items []interface{}) ([]byte, error) {
	return yaml.Marshal(yamlEntries(items))
}

func yamlEntries(items []interface{}) []core.YAMLEntry {
	var entries []core.YAMLEntry
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		e := core.YAMLEntry{}
		e.Name, _ = m["name"].(string)
		e.Description, _ = m["description"].(string)
		e.URL, _ = m["url"].(string)
		e.Action, _ = m["action"].(string)
		e.Hidden, _ = m["hidden"].(bool)
		e.Quick, _ = m["quick"].(bool)
		e.Input, _ = m["input"].(string)
		if tags, _ := m["tags"].([]interface{}); len(tags) > 0 {
			for _, t := range tags {
				if tag, ok := t.(string); ok {
					e.Tags = append(e.Tags, tag)
				}
			}
		}
		if children, _ := m["children"].([]interface{}); len(children) > 0 {
			e.Children = yamlEntries(children)
		}
		entries = append(entries, e)
	}
	return entries
}

// CheckMenuStale reports whether the API has a newer menu than the local cache (or
// there is no cache). Used by the tui's background sync check; it does not modify the
// cache. A failure is returned, not read as "not stale", so the menu can say it
// couldn't check (Said gives the words): an *AuthError under it when signing in failed.
func CheckMenuStale(configDir string) (bool, error) {
	if tree, ok := workMachineTree(); ok {
		doc, err := fetchWork(tree)
		if err != nil {
			return false, fail("couldn't check for a newer menu", err)
		}
		return menuNewerThanCache(configDir, doc.UpdatedAt)
	}
	token, err := ReadAuthToken()
	if err != nil {
		return false, fail("couldn't check for a newer menu", signInFailed(err))
	}
	sub, err := SubFromToken(token)
	if err != nil {
		return false, fail("couldn't check for a newer menu", fail("this PC's sign-in doesn't say whose menu it is", err))
	}

	_, _, updatedAt, err := FetchTree(token, MenuTreeID(sub))
	if err != nil {
		return false, fail("couldn't check for a newer menu", err)
	}
	return menuNewerThanCache(configDir, updatedAt)
}

// menuNewerThanCache reports whether a tree saved at updatedAt is newer than the cache.
func menuNewerThanCache(configDir, updatedAt string) (bool, error) {
	if updatedAt == "" {
		return false, nil // never saved
	}
	serverTime, err := time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return false, fail("couldn't check for a newer menu", fail("the menu service's answer was unreadable", fmt.Errorf("updatedAt %q: %w", updatedAt, err)))
	}

	info, err := os.Stat(filepath.Join(configDir, "menu-cache.yaml"))
	if err != nil {
		return true, nil // no cache = stale
	}
	return serverTime.After(info.ModTime()), nil
}
