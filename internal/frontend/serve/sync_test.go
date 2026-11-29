package serve

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/base/testenv"
	"reasonix/internal/contract/config"
	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/ext/skill"
	"reasonix/internal/session/control"
)

// newSyncServer is one serve with its kernel pointed at a seeded home. The
// grant decides whether config writes are open, which is the difference an
// untrusted listener must show for a route that lands credentials on disk.
func newSyncServer(t *testing.T, grant bool) (*Server, string) {
	t.Helper()
	home := testenv.TempDir(t)
	project := testenv.TempDir(t)
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	writeSyncSeedConfig(t, home)
	writeSyncSeedPlugin(t, home)
	store := skill.New(skill.Options{HomeDir: home, ProjectRoot: project, SuppressWarnings: true})
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{
		Sink: bc, Label: "sync", ModelRef: "relay/sonnet", SessionDir: testenv.TempDir(t), WorkspaceRoot: project,
		SkillStore: store, AllSkillStore: store,
	})
	t.Cleanup(ctrl.Close)
	closeSharedCatalogsOnCleanup(t)
	s := New(ctrl, bc, config.ServeConfig{})
	if grant {
		s.AllowProviderEdit()
	}
	return s, home
}

func writeSyncSeedConfig(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, "config.toml")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `default_model = "relay/sonnet"

[[providers]]
name = "relay"
kind = "openai"
base_url = "https://relay.example/v1"
models = ["sonnet"]
default = "sonnet"
api_key_env = "RELAY_API_KEY"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.SetCredential("RELAY_API_KEY", "relay-secret"); err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(home, ".reasonix", "skills", "shared-skill", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skills), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skills, []byte("---\ndescription: travels\n---\nshared body"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeSyncSeedPlugin(t *testing.T, home string) {
	t.Helper()
	root := filepath.Join(home, "plugins", "packx")
	body := filepath.Join(root, "reasonix-plugin.json")
	if err := os.MkdirAll(filepath.Dir(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(body, []byte(`{"apiVersion":"reasonix.io/plugin/v2","name":"packx","version":"1.0.0","description":"route pack"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pluginpkg.Upsert(home, pluginpkg.InstalledPlugin{Name: "packx", Root: "plugins/packx", Version: "1.0.0", Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func syncServe(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(operatorHandler(s))
	t.Cleanup(srv.Close)
	return srv
}

func syncGet(t *testing.T, base, path string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func syncPost(t *testing.T, base, path, body string) (int, []byte) {
	t.Helper()
	resp, err := http.Post(base+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func syncCodeOf(t *testing.T, body []byte) string {
	t.Helper()
	var reason Reason
	if err := json.Unmarshal(body, &reason); err != nil {
		t.Fatalf("refusal body did not parse: %v (%s)", err, body)
	}
	return reason.Code
}

func TestSyncInventoryRouteListsAndFilters(t *testing.T) {
	s, _ := newSyncServer(t, false)
	srv := syncServe(t, s)

	status, body := syncGet(t, srv.URL, "/sync/inventory")
	if status != http.StatusOK {
		t.Fatalf("GET /sync/inventory = %d (%s)", status, body)
	}
	var inv control.SyncInventory
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatalf("inventory did not parse: %v", err)
	}
	var categories []string
	for _, view := range inv.Categories {
		categories = append(categories, view.Category)
	}
	if len(categories) != 4 {
		t.Fatalf("categories = %v, want all four", categories)
	}

	status, body = syncGet(t, srv.URL, "/sync/inventory?categories=skill,plugin")
	if status != http.StatusOK {
		t.Fatalf("filtered inventory = %d (%s)", status, body)
	}
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatal(err)
	}
	if len(inv.Categories) != 2 {
		t.Fatalf("filtered categories = %+v, want skill and plugin", inv.Categories)
	}

	status, body = syncGet(t, srv.URL, "/sync/inventory?categories=theme")
	if status != http.StatusBadRequest || syncCodeOf(t, body) != "sync.bad_category" {
		t.Fatalf("unknown category = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
}

func TestSyncExportRouteRefusesByIdentity(t *testing.T) {
	s, _ := newSyncServer(t, false)
	srv := syncServe(t, s)

	status, body := syncPost(t, srv.URL, "/sync/export", `{"category":"provider","ids":["no-such"]}`)
	if status != http.StatusBadRequest || syncCodeOf(t, body) != "sync.unknown_item" {
		t.Fatalf("unknown id = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
	status, body = syncPost(t, srv.URL, "/sync/export", `{"category":"theme"}`)
	if status != http.StatusBadRequest || syncCodeOf(t, body) != "sync.bad_category" {
		t.Fatalf("bad category = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
	// Credentials leave only through a granted host client.
	status, body = syncPost(t, srv.URL, "/sync/export", `{"category":"provider","includeCredentials":true}`)
	if status != http.StatusForbidden || syncCodeOf(t, body) != "sync.editing_disabled" {
		t.Fatalf("ungranted credential export = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
	status, body = syncPost(t, srv.URL, "/sync/export", `{"category":"provider"}`)
	if status != http.StatusOK {
		t.Fatalf("plain export = %d (%s)", status, body)
	}
	var payload control.SyncExportPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Items) != 1 || payload.Items[0].ID != "relay" || payload.Items[0].Provider == nil {
		t.Fatalf("export payload = %+v, want the relay provider", payload.Items)
	}
	if payload.Items[0].Provider.Credential != "" {
		t.Fatalf("plain export carried a credential")
	}
}

func TestSyncApplyRouteRefusesWithoutTheHostGrant(t *testing.T) {
	s, _ := newSyncServer(t, false)
	srv := syncServe(t, s)
	status, body := syncPost(t, srv.URL, "/sync/apply", `{"category":"skill","items":[]}`)
	if status != http.StatusForbidden || syncCodeOf(t, body) != "sync.editing_disabled" {
		t.Fatalf("ungranted apply = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
}

func TestSyncApplyRouteAnswersStatusesAndStaleConflict(t *testing.T) {
	s, home := newSyncServer(t, true)
	srv := syncServe(t, s)

	status, body := syncGet(t, srv.URL, "/sync/inventory?categories=provider")
	if status != http.StatusOK {
		t.Fatal(status)
	}
	var inv control.SyncInventory
	if err := json.Unmarshal(body, &inv); err != nil {
		t.Fatal(err)
	}
	item := inv.Categories[0].Items[0]
	if item.ID != "relay" {
		t.Fatalf("inventory row = %+v", item)
	}
	// A no-op apply: the target still carries the fingerprint the caller read.
	req := map[string]any{
		"category": "provider",
		"items": []map[string]any{{
			"payload": map[string]any{
				"id": item.ID, "name": item.Name, "scope": item.Scope, "fingerprint": item.Fingerprint,
				"provider": map[string]any{"entry": map[string]any{"name": "relay", "kind": "openai", "baseUrl": "https://relay.example/v1", "models": []string{"sonnet"}, "default": "sonnet", "apiKeyEnv": "RELAY_API_KEY"}},
			},
			"decision":            "overwrite",
			"expectedFingerprint": item.Fingerprint,
		}},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	status, body = syncPost(t, srv.URL, "/sync/apply", string(raw))
	if status != http.StatusOK {
		t.Fatalf("unchanged apply = %d (%s)", status, body)
	}
	var result control.SyncApplyResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].Status != "updated" || result.Items[0].Cause != "unchanged" {
		t.Fatalf("apply result = %+v, want updated/unchanged", result.Items)
	}

	// The target moved on disk after the caller read it: a whole apply whose
	// every item is stale is a conflict, not a success.
	moved := strings.ReplaceAll(readFileSync(t, filepath.Join(home, "config.toml")), "https://relay.example/v1", "https://moved.example/v1")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	status, body = syncPost(t, srv.URL, "/sync/apply", string(raw))
	if status != http.StatusConflict || syncCodeOf(t, body) != "sync.stale_target" {
		t.Fatalf("stale-only apply = %d %s (%s)", status, syncCodeOf(t, body), body)
	}

	status, body = syncPost(t, srv.URL, "/sync/apply", `{not json`)
	if status != http.StatusBadRequest || syncCodeOf(t, body) != "request.bad_body" {
		t.Fatalf("bad body = %d %s (%s)", status, syncCodeOf(t, body), body)
	}
}

func readFileSync(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
