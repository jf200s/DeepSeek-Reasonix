package control

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/base/testenv"
	"reasonix/internal/contract/config"
	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/ext/skill"
)

// syncUseHome points the process's Reasonix home at dir for the rest of the
// test. Sync reads and writes user-level config through the process binding,
// like every other controller capability.
func syncUseHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("REASONIX_HOME", dir)
}

func syncNewController(t *testing.T, home, project string) *Controller {
	t.Helper()
	store := skill.New(skill.Options{HomeDir: home, ProjectRoot: project, SuppressWarnings: true})
	return New(Options{AllSkillStore: store, SkillStore: store, WorkspaceRoot: project})
}

func syncWriteFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// syncSeedConfig writes the user config of a fixture home: one provider, one
// user-owned MCP entry. The provider names a credential slot a key rides in.
func syncSeedConfig(t *testing.T, home string) {
	t.Helper()
	syncWriteFile(t, filepath.Join(home, "config.toml"), `default_model = "relay/sonnet"

[[providers]]
name = "relay"
kind = "openai"
base_url = "https://relay.example/v1"
models = ["sonnet"]
default = "sonnet"
api_key_env = "RELAY_API_KEY"

[[plugins]]
name = "ops"
type = "http"
url = "http://127.0.0.1:1/mcp"
`)
	if _, err := config.SetCredential("RELAY_API_KEY", "relay-secret"); err != nil {
		t.Fatal(err)
	}
}

// syncSeedProject writes what a sync must never carry: a project provider, a
// project .mcp.json entry, and a project-scope skill.
func syncSeedProject(t *testing.T, project string) {
	t.Helper()
	syncWriteFile(t, filepath.Join(project, "reasonix.toml"), `default_model = "project-only/x"

[[providers]]
name = "project-only"
kind = "openai"
base_url = "https://project.example/v1"
model = "x"

[[plugins]]
name = "project-mcp"
type = "http"
url = "http://127.0.0.1:3/mcp"
`)
	syncWriteFile(t, filepath.Join(project, ".mcp.json"), `{"mcpServers":{"local-only":{"type":"http","url":"http://127.0.0.1:2/mcp"}}}`)
	syncWriteFile(t, filepath.Join(project, ".reasonix", "skills", "local-skill", "SKILL.md"), "---\ndescription: stays here\n---\nproject body")
}

func syncSeedPlugin(t *testing.T, home string) {
	t.Helper()
	root := filepath.Join(home, "plugins", "packx")
	syncWriteFile(t, filepath.Join(root, "reasonix-plugin.json"), `{"apiVersion":"reasonix.io/plugin/v2","name":"packx","version":"1.2.0","description":"sync fixture pack","skills":["skills"]}`)
	syncWriteFile(t, filepath.Join(root, "skills", "demo", "SKILL.md"), "---\ndescription: from packx\n---\npack body")
	syncWriteFile(t, filepath.Join(root, "README.md"), "pack readme")
	if err := pluginpkg.Upsert(home, pluginpkg.InstalledPlugin{
		Name: "packx", Root: "plugins/packx", Version: "1.2.0", Description: "sync fixture pack", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func syncItemsOf(t *testing.T, inv SyncInventory, cat SyncCategory) []SyncItem {
	t.Helper()
	for _, view := range inv.Categories {
		if view.Category == string(cat) {
			return view.Items
		}
	}
	t.Fatalf("inventory has no %s category: %+v", cat, inv)
	return nil
}

func syncItemIDs(items []SyncItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

func syncPayloadOf(payload SyncItemPayload, section string) bool {
	switch section {
	case "provider":
		return payload.Provider != nil
	case "skill":
		return payload.Skill != nil
	case "mcp":
		return payload.Mcp != nil
	case "plugin":
		return payload.Plugin != nil
	}
	return false
}

// TestSyncInventoryListsOnlyMachineLevelEntities holds the scope boundary:
// project reasonix.toml, project .mcp.json, project skills and built-in skills
// belong to a folder or to the product, never to a sync.
func TestSyncInventoryListsOnlyMachineLevelEntities(t *testing.T) {
	home := testenv.TempDir(t)
	project := testenv.TempDir(t)
	syncUseHome(t, home)
	syncSeedConfig(t, home)
	syncSeedProject(t, project)
	syncSeedPlugin(t, home)
	c := syncNewController(t, home, project)
	if _, err := c.CreateSkill("shared-skill", skill.ScopeGlobal, "---\ndescription: travels\n---\nshared body"); err != nil {
		t.Fatal(err)
	}

	inv, err := c.SyncInventory(nil)
	if err != nil {
		t.Fatalf("SyncInventory: %v", err)
	}
	if got := syncItemIDs(syncItemsOf(t, inv, SyncProvider)); !slices.Contains(got, "relay") || slices.Contains(got, "project-only") {
		t.Fatalf("provider items = %v, want relay without the project provider", got)
	}
	if got := syncItemIDs(syncItemsOf(t, inv, SyncMcp)); !slices.Contains(got, "ops") || slices.Contains(got, "local-only") || slices.Contains(got, "project-mcp") {
		t.Fatalf("mcp items = %v, want the user entry without project declarations", got)
	}
	if got := syncItemIDs(syncItemsOf(t, inv, SyncSkill)); !slices.Contains(got, "shared-skill") || slices.Contains(got, "local-skill") || slices.Contains(got, "init") {
		t.Fatalf("skill items = %v, want the global skill without project and builtin ones", got)
	}
	if got := syncItemIDs(syncItemsOf(t, inv, SyncPlugin)); !slices.Contains(got, "packx") {
		t.Fatalf("plugin items = %v, want packx", got)
	}
	if item, _ := syncItemOf(t, inv, SyncProvider, "relay"); !item.HasCredential {
		t.Fatalf("relay reports no credential although the store holds one: %+v", item)
	}

	asked, err := c.SyncInventory([]SyncCategory{SyncSkill})
	if err != nil {
		t.Fatalf("SyncInventory(skill): %v", err)
	}
	if len(asked.Categories) != 1 || asked.Categories[0].Category != string(SyncSkill) {
		t.Fatalf("asked inventory = %+v, want the skill category only", asked)
	}
}

func syncItemOf(t *testing.T, inv SyncInventory, cat SyncCategory, id string) (SyncItem, bool) {
	t.Helper()
	for _, item := range syncItemsOf(t, inv, cat) {
		if item.ID == id {
			return item, true
		}
	}
	return SyncItem{}, false
}

// TestSyncExportFingerprintsAreStableAndMatchInventory is what lets a desktop
// diff two machines: the same entity inventoried twice digests identically,
// and the exported payload digests as its inventory row said.
func TestSyncExportFingerprintsAreStableAndMatchInventory(t *testing.T) {
	home := testenv.TempDir(t)
	project := testenv.TempDir(t)
	syncUseHome(t, home)
	syncSeedConfig(t, home)
	syncSeedProject(t, project)
	syncSeedPlugin(t, home)
	c := syncNewController(t, home, project)
	if _, err := c.CreateSkill("shared-skill", skill.ScopeGlobal, "---\ndescription: travels\n---\nshared body"); err != nil {
		t.Fatal(err)
	}

	inv, err := c.SyncInventory(nil)
	if err != nil {
		t.Fatalf("SyncInventory: %v", err)
	}
	again, err := c.SyncInventory(nil)
	if err != nil {
		t.Fatalf("SyncInventory again: %v", err)
	}
	for _, cat := range syncCategories {
		first, second := syncItemsOf(t, inv, cat), syncItemsOf(t, again, cat)
		if len(first) != len(second) {
			t.Fatalf("%s: two inventories disagree in size: %d vs %d", cat, len(first), len(second))
		}
		for i := range first {
			if first[i].Fingerprint != second[i].Fingerprint {
				t.Fatalf("%s/%s: fingerprint is not stable across reads: %q vs %q", cat, first[i].ID, first[i].Fingerprint, second[i].Fingerprint)
			}
		}
	}
	for _, cat := range syncCategories {
		payload, err := c.SyncExport(SyncExportRequest{Category: string(cat)})
		if err != nil {
			t.Fatalf("SyncExport(%s): %v", cat, err)
		}
		if payload.Category != string(cat) {
			t.Fatalf("payload names %q, want %q", payload.Category, cat)
		}
		if len(payload.Items) != len(syncItemsOf(t, inv, cat)) {
			t.Fatalf("%s: exported %d items, inventory lists %d", cat, len(payload.Items), len(syncItemsOf(t, inv, cat)))
		}
		for _, p := range payload.Items {
			if !syncPayloadOf(p, string(cat)) {
				t.Fatalf("%s/%s: payload carries no %s section: %+v", cat, p.ID, cat, p)
			}
			item, ok := syncItemOf(t, inv, cat, p.ID)
			if !ok {
				t.Fatalf("%s: exported unknown id %q", cat, p.ID)
			}
			if item.Fingerprint != p.Fingerprint {
				t.Fatalf("%s/%s: payload fingerprint %q departs from inventory %q", cat, p.ID, p.Fingerprint, item.Fingerprint)
			}
		}
	}
}

// TestSyncExportApplyRoundTripIntoSecondHome moves the whole inventory of one
// fixture home into an empty one and reads the result back through real
// reads: the config file, the skill store, the plugin state.
func TestSyncExportApplyRoundTripIntoSecondHome(t *testing.T) {
	homeA := testenv.TempDir(t)
	projectA := testenv.TempDir(t)
	syncUseHome(t, homeA)
	syncSeedConfig(t, homeA)
	syncSeedProject(t, projectA)
	syncSeedPlugin(t, homeA)
	a := syncNewController(t, homeA, projectA)
	if _, err := a.CreateSkill("shared-skill", skill.ScopeGlobal, "---\ndescription: travels\n---\nshared body"); err != nil {
		t.Fatal(err)
	}
	exportProvider, err := a.SyncExport(SyncExportRequest{Category: string(SyncProvider), IncludeCredentials: true})
	if err != nil {
		t.Fatalf("SyncExport(provider): %v", err)
	}
	exportSkill, err := a.SyncExport(SyncExportRequest{Category: string(SyncSkill)})
	if err != nil {
		t.Fatalf("SyncExport(skill): %v", err)
	}
	exportMcp, err := a.SyncExport(SyncExportRequest{Category: string(SyncMcp)})
	if err != nil {
		t.Fatalf("SyncExport(mcp): %v", err)
	}
	exportPlugin, err := a.SyncExport(SyncExportRequest{Category: string(SyncPlugin)})
	if err != nil {
		t.Fatalf("SyncExport(plugin): %v", err)
	}
	providerPayload := exportProvider.Items[0]
	if providerPayload.Provider.Credential != "relay-secret" {
		t.Fatalf("exported credential = %q, want the stored key", providerPayload.Provider.Credential)
	}

	homeB := testenv.TempDir(t)
	projectB := testenv.TempDir(t)
	syncUseHome(t, homeB)
	b := syncNewController(t, homeB, projectB)

	applied, err := b.SyncApply(SyncApplyRequest{Category: string(SyncProvider), Items: []SyncApplyItem{
		{Payload: providerPayload, Decision: SyncDecisionOverwrite},
	}})
	if err != nil {
		t.Fatalf("SyncApply(provider): %v", err)
	}
	if len(applied.Items) != 1 || applied.Items[0].Status != SyncStatusApplied {
		t.Fatalf("provider apply = %+v, want one applied item", applied.Items)
	}
	for _, tc := range []struct {
		cat SyncCategory
		req SyncExportPayload
	}{
		{SyncSkill, exportSkill},
		{SyncMcp, exportMcp},
		{SyncPlugin, exportPlugin},
	} {
		items := make([]SyncApplyItem, 0, len(tc.req.Items))
		for _, p := range tc.req.Items {
			items = append(items, SyncApplyItem{Payload: p, Decision: SyncDecisionOverwrite})
		}
		result, err := b.SyncApply(SyncApplyRequest{Category: string(tc.cat), Items: items})
		if err != nil {
			t.Fatalf("SyncApply(%s): %v", tc.cat, err)
		}
		for _, r := range result.Items {
			if r.Status != SyncStatusApplied {
				t.Fatalf("%s/%s: status %q cause %q detail %q, want applied", tc.cat, r.ID, r.Status, r.Cause, r.Detail)
			}
		}
	}

	cfg, err := config.LoadForRootReadOnly(projectB)
	if err != nil {
		t.Fatal(err)
	}
	var providerNames, mcpNames []string
	for _, p := range cfg.Providers {
		providerNames = append(providerNames, p.Name)
	}
	for _, p := range cfg.Plugins {
		mcpNames = append(mcpNames, p.Name)
	}
	if !slices.Contains(providerNames, "relay") {
		t.Fatalf("providers in the second home = %v, want relay", providerNames)
	}
	if !slices.Contains(mcpNames, "ops") {
		t.Fatalf("configured MCP names in the second home = %v, want ops", mcpNames)
	}
	if b.ConfiguredMCPNames() == nil || !slices.Contains(b.ConfiguredMCPNames(), "ops") {
		t.Fatalf("ConfiguredMCPNames = %v, want ops", b.ConfiguredMCPNames())
	}
	skillBody, err := os.ReadFile(filepath.Join(homeB, ".reasonix", "skills", "shared-skill", "SKILL.md"))
	if err != nil {
		t.Fatalf("synced skill file: %v", err)
	}
	if !strings.Contains(string(skillBody), "shared body") {
		t.Fatalf("synced skill body lost its content: %q", skillBody)
	}
	if !slices.ContainsFunc(b.AllSkills(), func(sk skill.Skill) bool { return sk.Name == "shared-skill" }) {
		t.Fatalf("AllSkills in the second home lacks shared-skill: %+v", b.AllSkills())
	}
	st, err := pluginpkg.LoadState(homeB)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Plugins) != 1 || st.Plugins[0].Name != "packx" || !st.Plugins[0].Enabled {
		t.Fatalf("plugin state in the second home = %+v, want packx enabled", st.Plugins)
	}
	if _, err := os.Stat(filepath.Join(homeB, "plugins", "packx", "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("packaged skill file missing after apply: %v", err)
	}
	if res := config.ResolveCredentialForRootGlobalFirst(projectB, "RELAY_API_KEY"); !res.Set || res.Value != "relay-secret" {
		t.Fatalf("credential in the second home = %+v, want the stored key", res)
	}
}

// TestSyncApplyRefusesAStaleReading keeps the guard honest: a target that
// changed since the caller inventoried it is skipped, never overwritten.
func TestSyncApplyRefusesAStaleReading(t *testing.T) {
	homeA := testenv.TempDir(t)
	projectA := testenv.TempDir(t)
	syncUseHome(t, homeA)
	syncSeedConfig(t, homeA)
	a := syncNewController(t, homeA, projectA)
	payload, err := a.SyncExport(SyncExportRequest{Category: string(SyncProvider), IDs: []string{"relay"}})
	if err != nil {
		t.Fatalf("SyncExport: %v", err)
	}

	homeB := testenv.TempDir(t)
	projectB := testenv.TempDir(t)
	syncUseHome(t, homeB)
	syncSeedConfig(t, homeB)
	syncWriteFile(t, filepath.Join(homeB, "config.toml"), strings.ReplaceAll(
		fileRead(t, filepath.Join(homeB, "config.toml")), "https://relay.example/v1", "https://other.example/v1"))
	b := syncNewController(t, homeB, projectB)

	result, err := b.SyncApply(SyncApplyRequest{Category: string(SyncProvider), Items: []SyncApplyItem{
		{Payload: payload.Items[0], Decision: SyncDecisionOverwrite, ExpectedFingerprint: payload.Items[0].Fingerprint},
	}})
	if err != nil {
		t.Fatalf("SyncApply: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].Status != SyncStatusSkipped || result.Items[0].Cause != SyncCauseStale {
		t.Fatalf("apply result = %+v, want one skipped/stale item", result.Items)
	}
	if result.Items[0].Detail != "" {
		t.Fatalf("a stale cause carries prose %q; the cause is the identity", result.Items[0].Detail)
	}
	cfg := config.LoadForEditWithoutCredentials(config.UserConfigPath())
	for _, p := range cfg.Providers {
		if p.Name == "relay" && p.BaseURL != "https://other.example/v1" {
			t.Fatalf("a stale apply overwrote the target: base_url = %q", p.BaseURL)
		}
	}
}

func fileRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestSyncApplyReportsUnchangedAndSkippedByUser keeps the remaining causes
// honest: an identical payload is a no-op, and a skip decision leaves the
// target as it is.
func TestSyncApplyReportsUnchangedAndSkippedByUser(t *testing.T) {
	homeA := testenv.TempDir(t)
	projectA := testenv.TempDir(t)
	syncUseHome(t, homeA)
	syncSeedConfig(t, homeA)
	a := syncNewController(t, homeA, projectA)
	if _, err := a.CreateSkill("shared-skill", skill.ScopeGlobal, "---\ndescription: travels\n---\nshared body"); err != nil {
		t.Fatal(err)
	}
	payload, err := a.SyncExport(SyncExportRequest{Category: string(SyncSkill)})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Items) == 0 {
		t.Fatal("fixture exported no skills")
	}

	homeB := testenv.TempDir(t)
	projectB := testenv.TempDir(t)
	syncUseHome(t, homeB)
	b := syncNewController(t, homeB, projectB)
	item := SyncApplyItem{Payload: payload.Items[0], Decision: SyncDecisionOverwrite}
	if _, err := b.SyncApply(SyncApplyRequest{Category: string(SyncSkill), Items: []SyncApplyItem{item}}); err != nil {
		t.Fatal(err)
	}
	item.ExpectedFingerprint = item.Payload.Fingerprint
	result, err := b.SyncApply(SyncApplyRequest{Category: string(SyncSkill), Items: []SyncApplyItem{item}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Items[0].Status != SyncStatusUpdated || result.Items[0].Cause != SyncCauseUnchanged {
		t.Fatalf("identical re-apply = %+v, want updated/unchanged", result.Items[0])
	}

	syncWriteFile(t, filepath.Join(homeB, ".reasonix", "skills", payload.Items[0].ID, "SKILL.md"), "---\ndescription: travels\n---\nLOCAL EDIT")
	conflict := SyncApplyItem{Payload: payload.Items[0], Decision: SyncDecisionSkip, ExpectedFingerprint: payload.Items[0].Fingerprint}
	// The local edit moved the target away from the fingerprint the caller saw.
	skipped, err := b.SyncApply(SyncApplyRequest{Category: string(SyncSkill), Items: []SyncApplyItem{conflict}})
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Items[0].Status != SyncStatusSkipped || skipped.Items[0].Cause != SyncCauseStale {
		t.Fatalf("conflicting skip = %+v, want skipped/stale", skipped.Items[0])
	}
	body := fileRead(t, filepath.Join(homeB, ".reasonix", "skills", payload.Items[0].ID, "SKILL.md"))
	if !strings.Contains(body, "LOCAL EDIT") {
		t.Fatalf("a skipped apply changed the target: %q", body)
	}
}

// TestSyncExportUnknownItemIsARequestRefusal: an id this machine does not
// carry is not an empty payload, it is a named refusal.
func TestSyncExportUnknownItemIsARequestRefusal(t *testing.T) {
	home := testenv.TempDir(t)
	project := testenv.TempDir(t)
	syncUseHome(t, home)
	syncSeedConfig(t, home)
	c := syncNewController(t, home, project)
	_, err := c.SyncExport(SyncExportRequest{Category: string(SyncProvider), IDs: []string{"no-such-provider"}})
	if !errors.Is(err, ErrSyncUnknownItem) {
		t.Fatalf("SyncExport(unknown id) = %v, want ErrSyncUnknownItem", err)
	}
	_, err = c.SyncExport(SyncExportRequest{Category: "theme"})
	if !errors.Is(err, ErrSyncBadCategory) {
		t.Fatalf("SyncExport(bad category) = %v, want ErrSyncBadCategory", err)
	}
}
