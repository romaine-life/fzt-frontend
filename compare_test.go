package frontend

// Records the Go package's answers for the Rust crate to replay (ATT-139):
//
//	FZT_FRONTEND_RECORD=1 go test -run TestRecordForRust
//
// writes rust/tests/data/cases.json. Each kind of case is what something reads: the menu
// cache's YAML (read back by fzt's loader), the menu service's answers as this package
// reads them, what the screen says for a failure, the save's JSON (the tree the service
// stores) and a work machine's tree file (committed to git), and whether a saved menu is
// newer than the cache.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	authclient "forgejo.romaine.life/ordos/auth-client"
	"forgejo.romaine.life/ordos/fzt/core"
)

type recordedCases struct {
	YAML      []yamlCase      `json:"yaml"`
	Answers   []answerCase    `json:"answers"`
	Statuses  []statusCase    `json:"statuses"`
	SignIns   []signInCase    `json:"signIns"`
	Serialize []serializeCase `json:"serialize"`
	Newer     []newerCase     `json:"newer"`
}

type yamlCase struct {
	Menu string `json:"menu"` // the tree's JSON
	YAML string `json:"yaml"` // MenuToYAML
}

type answerCase struct {
	Body      string `json:"body"`
	Failed    bool   `json:"failed"`
	Tree      string `json:"tree"` // the tree read, as JSON
	Version   int    `json:"version"`
	UpdatedAt string `json:"updatedAt"`
}

type statusCase struct {
	Status int    `json:"status"`
	Said   string `json:"said"`
	Error  string `json:"error"`
}

type signInCase struct {
	Kind  string `json:"kind"`
	Said  string `json:"said"`
	Error string `json:"error"`
}

type serializeCase struct {
	YAML     string `json:"yaml"`
	JSON     string `json:"json"`     // json.Marshal of SerializeTree, as a save sends it
	WorkFile string `json:"workFile"` // the work machine's tree file holding it
}

type newerCase struct {
	UpdatedAt string `json:"updatedAt"`
	CacheUnix int64  `json:"cacheUnix"` // the cache's modification time; 0: no cache
	CacheNano int64  `json:"cacheNano"`
	Newer     bool   `json:"newer"`
	Failed    bool   `json:"failed"`
	Said      string `json:"said"`
}

// randomMenu is a menu as the service might hold one: names and texts that need
// quoting in YAML, the keys MenuToYAML reads and some it doesn't, and values of the
// wrong type.
func randomMenu(r *rand.Rand, depth int) []interface{} {
	texts := []string{"plain", "with: colon", "#hash", "- dash", "yes", "no", "on", "true", "null", "~", "123", "1.5",
		"", " leading", "trailing ", "quote's", "\"double\"", "back\\slash", "tab\there", "new\nline", "é ünïcödé",
		"🔥 emoji", "[list]", "{map}", "a & b < c > d", "*star", "&anchor", "!tag", "%pct", "@at", "`tick`", "|pipe", ">gt",
		"0x1F", "1e3", ".inf", "control\x01char", "\x7f", "multi\nline\ntext\n"}
	pick := func() string { return texts[r.Intn(len(texts))] }
	n := r.Intn(5)
	if depth == 0 {
		n++
	}
	var out []interface{}
	for i := 0; i < n; i++ {
		if r.Intn(15) == 0 {
			out = append(out, pick()) // not an object
			continue
		}
		m := map[string]interface{}{}
		if r.Intn(8) != 0 {
			m["name"] = pick()
		}
		for _, k := range []string{"description", "url", "action", "input"} {
			if r.Intn(3) == 0 {
				m[k] = pick()
			}
		}
		if r.Intn(10) == 0 {
			m["action"] = 42.0
		}
		for _, k := range []string{"hidden", "quick"} {
			if r.Intn(4) == 0 {
				m[k] = r.Intn(2) == 0
			}
		}
		if r.Intn(10) == 0 {
			m["quick"] = "true"
		}
		if r.Intn(3) == 0 {
			var tags []interface{}
			for j := r.Intn(4); j > 0; j-- {
				if r.Intn(6) == 0 {
					tags = append(tags, 7.0)
				} else {
					tags = append(tags, pick())
				}
			}
			m["tags"] = tags
		}
		if r.Intn(6) == 0 {
			m["_ref"] = "other"
			m["checklist"] = true
		}
		if depth < 3 && r.Intn(3) == 0 {
			m["children"] = randomMenu(r, depth+1)
		}
		out = append(out, m)
	}
	return out
}

const serializeMenus = `
- name: lights
  description: the house's lights
  tags: [home, "a & b"]
  children:
    - name: on
      action: lights on <all>
    - name: off
      action: lights off
      quick: true
      hidden: true
- name: repos
  children:
    - name: fzt
      url: https://forgejo.romaine.life/ordos/fzt?a=1&b=2
    - name: tuner
      action: tuner
      input: which string
- name: empty folder
  children: []
- name: "é ünïcödé"
  description: "quote \" and \\"
`

func TestRecordForRust(t *testing.T) {
	if os.Getenv("FZT_FRONTEND_RECORD") == "" {
		t.Skip("FZT_FRONTEND_RECORD=1 records the Rust crate's cases")
	}
	var rec recordedCases
	r := rand.New(rand.NewSource(139))

	// The menu cache's YAML.
	for i := 0; i < 400; i++ {
		menu := randomMenu(r, 0)
		if i == 0 {
			menu = nil
		}
		js, _ := json.Marshal(menu)
		var decoded []interface{}
		json.Unmarshal(js, &decoded)
		y, err := MenuToYAML(decoded)
		if err != nil {
			t.Fatal(err)
		}
		rec.YAML = append(rec.YAML, yamlCase{Menu: string(js), YAML: string(y)})
	}

	// The service's answers, as FetchTree reads them.
	bodies := []string{
		`{"tree":[],"version":0,"updatedAt":null}`,
		`{"id":"x-menu","tree":[{"name":"a"}],"version":7,"updatedAt":"2026-12-05T10:00:00.123Z"}`,
		`{"tree":{"name":"an object"},"version":1}`,
		`{"tree":[1,"two",{"three":3}],"version":2.5}`,
		`{"tree":null,"version":"3"}`,
		`{"version":4,"updatedAt":5}`,
		`{"tree":[],"version":1e3}`,
		`null`, `[]`, `"text"`, `{`, ``, `{"tree":[]} trailing`,
		`{"tree":[{"name":"dup"}],"tree":[{"name":"second"}],"version":9}`,
		`{"Tree":[{"name":"case"}],"VERSION":3,"updatedat":"2026-01-01T00:00:00Z"}`,
	}
	for _, b := range bodies {
		var result struct {
			Tree      []interface{} `json:"tree"`
			Version   int           `json:"version"`
			UpdatedAt *string       `json:"updatedAt"`
		}
		c := answerCase{Body: b}
		if err := json.Unmarshal([]byte(b), &result); err != nil {
			c.Failed = true
		} else {
			tree, _ := json.Marshal(result.Tree)
			c.Tree, c.Version = string(tree), result.Version
			if result.UpdatedAt != nil {
				c.UpdatedAt = *result.UpdatedAt
			}
		}
		rec.Answers = append(rec.Answers, c)
	}

	// What the screen says for an answer the service turned down.
	for _, s := range []int{301, 400, 401, 403, 404, 409, 410, 422, 429, 500, 502, 503, 504, 599} {
		err := fmt.Errorf("wrapped: %w", fail("the menu didn't sync", answered(s)))
		rec.Statuses = append(rec.Statuses, statusCase{Status: s, Said: Said(err, "menu sync failed"), Error: fail("the menu didn't sync", answered(s)).Error()})
	}

	// What the screen says for a sign-in that failed.
	for _, kind := range []string{"unreachable", "timeout", "refused", "key", "unregistered", "other", ""} {
		cause := error(&authclient.AuthError{Kind: kind, Reason: "reason", Detail: "the detail"})
		if kind == "" {
			cause = errors.New("not an auth error")
		}
		err := fail("the menu didn't sync", signInFailed(cause))
		rec.SignIns = append(rec.SignIns, signInCase{Kind: kind, Said: Said(err, "x"), Error: err.Error()})
	}

	// The save's JSON and the work machine's file.
	for _, y := range []string{serializeMenus, "- name: one\n", "[]\n"} {
		items, err := core.LoadYAMLFromString(y)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := core.NewState(items, core.Config{Tiered: true})
		tree := core.SerializeTree(s.TopCtx())
		js, _ := json.Marshal(map[string]interface{}{"tree": tree, "baseVersion": 3})
		doc := treeDoc{Version: 4, UpdatedAt: "2026-12-05T10:00:00.000Z", Tree: tree}
		var text bytes.Buffer
		enc := json.NewEncoder(&text)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		enc.Encode(doc)
		rec.Serialize = append(rec.Serialize, serializeCase{YAML: y, JSON: string(js), WorkFile: text.String()})
	}

	// Whether a saved menu is newer than the cache.
	dir := t.TempDir()
	cache := filepath.Join(dir, "menu-cache.yaml")
	base := time.Date(2026, 12, 5, 10, 0, 0, 500_000_000, time.UTC)
	for _, u := range []string{"", "2026-12-05T10:00:00.5Z", "2026-12-05T10:00:00.500000001Z", "2026-12-05T10:00:00.4Z",
		"2026-12-05T02:00:01-08:00", "2026-12-05T10:00:00Z", "2026-12-05 10:00:00", "garbage", "2026-13-05T10:00:00Z", "2026-12-05T10:00:00.123456789+05:30"} {
		for _, has := range []bool{true, false} {
			os.Remove(cache)
			c := newerCase{UpdatedAt: u}
			if has {
				os.WriteFile(cache, []byte("- name: x\n"), 0o644)
				os.Chtimes(cache, base, base)
				c.CacheUnix, c.CacheNano = base.Unix(), int64(base.Nanosecond())
			}
			newer, err := menuNewerThanCache(dir, u)
			c.Newer = newer
			if err != nil {
				c.Failed, c.Said = true, Said(err, "")
			}
			rec.Newer = append(rec.Newer, c)
		}
	}

	data, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("rust", "tests", "data", "cases.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("recorded %d yaml, %d answers, %d statuses, %d sign-ins, %d serialize, %d newer",
		len(rec.YAML), len(rec.Answers), len(rec.Statuses), len(rec.SignIns), len(rec.Serialize), len(rec.Newer))
}
