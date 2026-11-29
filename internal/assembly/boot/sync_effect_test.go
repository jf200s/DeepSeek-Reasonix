package boot

// Effect test for config sync: entities travel between two real Reasonix
// homes through the real Build assembly, and the sync capability leaves the
// cache-stable prefix untouched.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/contract/config"
	"reasonix/internal/contract/event"
	"reasonix/internal/contract/provider"
	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/ext/skill"
	"reasonix/internal/session/control"
)

// syncEffectSeed writes one fixture home: a provider, a user-owned MCP entry
// that boot never connects, a global skill, and an installed plugin package.
func syncEffectSeed(t *testing.T, home string) {
	t.Helper()
	writeFile(t, home, "config.toml", `default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-sync-effect"
base_url = "https://sync-effect.example/v1"
model = "x"
api_key_env = "SYNC_EFFECT_KEY"

[[plugins]]
name = "ops"
type = "http"
url = "http://127.0.0.1:1/mcp"
auto_start = false
`)
	// A stated Reasonix home keeps its global skills at <home>/skills; the
	// store resolves that root from ReasonixHomeDir directly.
	skillFile := filepath.Join(home, "skills", "synced-skill", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillFile, []byte("---\ndescription: travels\n---\nsynced body"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(home, "plugins", "packx")
	manifest := filepath.Join(pkg, "reasonix-plugin.json")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"apiVersion":"reasonix.io/plugin/v2","name":"packx","version":"1.0.0","description":"sync effect pack"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pluginpkg.Upsert(home, pluginpkg.InstalledPlugin{Name: "packx", Root: "plugins/packx", Version: "1.0.0", Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

// syncEffectBuild assembles over a stated home and workspace and runs one
// turn, returning the request that reached the provider boundary.
func syncEffectBuild(t *testing.T, home, workspace string, rec *effectRecordingProvider) (control.SessionAPI, provider.Request) {
	t.Helper()
	ctrl, err := Build(context.Background(), Options{Sink: event.Discard, Home: home, WorkspaceRoot: workspace})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	t.Cleanup(ctrl.Close)
	if err := ctrl.Run(context.Background(), "reply ok"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	reqs := agentRequests(rec.requests())
	if len(reqs) == 0 {
		t.Fatal("no agent request reached the provider boundary")
	}
	return ctrl, reqs[len(reqs)-1]
}

func TestEffectSyncMovesMachineEntitiesBetweenHomesWithoutMovingThePrefix(t *testing.T) {
	rec := &effectRecordingProvider{}
	provider.Register("boot-sync-effect", func(provider.Config) (provider.Provider, error) { return rec, nil })
	home := isolateConfigHome(t)
	homeA := filepath.Join(home, "sync-a")
	homeB := filepath.Join(home, "sync-b")
	workspace := robustTempDir(t)
	for _, dir := range []string{homeA, homeB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	approveWorkspace(t, workspace)

	syncUseHome(t, homeA)
	syncEffectSeed(t, homeA)

	ctrlA, requestA := syncEffectBuild(t, homeA, workspace, rec)
	prefixA := systemOf(requestA)

	cats := []control.SyncCategory{control.SyncProvider, control.SyncSkill, control.SyncMcp, control.SyncPlugin}
	payloads := map[control.SyncCategory][]control.SyncItemPayload{}
	for _, cat := range cats {
		exported, err := ctrlA.SyncExport(control.SyncExportRequest{Category: string(cat)})
		if err != nil {
			t.Fatalf("SyncExport(%s): %v", cat, err)
		}
		payloads[cat] = exported.Items
	}
	ctrlA.Close()

	// Home B starts with its own base config — the pieces a sync entry does
	// not carry — and a stale stand-in for the provider, so its assembly can
	// boot before anything is applied; the apply inventories B first.
	syncUseHome(t, homeB)
	writeFile(t, homeB, "config.toml", `default_model = "test-model"

[agent]
system_prompt = "BASE"

[[providers]]
name = "test-model"
kind = "boot-sync-effect"
base_url = "https://seed.example/v1"
model = "x"
`)
	apply, err := Build(context.Background(), Options{Sink: event.Discard, Home: homeB, WorkspaceRoot: workspace})
	if err != nil {
		t.Fatalf("Build (apply): %v", err)
	}
	targetInv, err := apply.SyncInventory([]control.SyncCategory{control.SyncProvider})
	if err != nil {
		t.Fatalf("SyncInventory (target): %v", err)
	}
	for _, cat := range cats {
		items := make([]control.SyncApplyItem, 0, len(payloads[cat]))
		for _, p := range payloads[cat] {
			expected := ""
			if cat == control.SyncProvider {
				for _, row := range targetInv.Categories[0].Items {
					if row.ID == p.ID {
						expected = row.Fingerprint
					}
				}
			}
			items = append(items, control.SyncApplyItem{Payload: p, Decision: control.SyncDecisionOverwrite, ExpectedFingerprint: expected})
		}
		result, err := apply.SyncApply(control.SyncApplyRequest{Category: string(cat), Items: items})
		if err != nil {
			t.Fatalf("SyncApply(%s): %v", cat, err)
		}
		for _, r := range result.Items {
			want := control.SyncStatusApplied
			if cat == control.SyncProvider {
				want = control.SyncStatusUpdated
			}
			if r.Status != want {
				t.Fatalf("%s/%s: status %q cause %q detail %q, want %s", cat, r.ID, r.Status, r.Cause, r.Detail, want)
			}
		}
	}
	apply.Close()

	syncUseHome(t, homeB)
	_, requestB := syncEffectBuild(t, homeB, workspace, rec)
	prefixB := systemOf(requestB)

	cfg, err := config.LoadForRootReadOnly(workspace)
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
	if !strings.Contains(strings.Join(providerNames, ","), "test-model") {
		t.Fatalf("providers in the second home = %v, want test-model", providerNames)
	}
	if !strings.Contains(strings.Join(mcpNames, ","), "ops") {
		t.Fatalf("configured MCP names in the second home = %v, want ops", mcpNames)
	}
	st, err := pluginpkg.LoadState(homeB)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Plugins) != 1 || st.Plugins[0].Name != "packx" {
		t.Fatalf("plugin state in the second home = %+v, want packx", st.Plugins)
	}
	if _, err := os.Stat(filepath.Join(homeB, "skills", "synced-skill", "SKILL.md")); err != nil {
		t.Fatalf("synced skill file missing: %v", err)
	}

	// The real reads through the second home's own kernel.
	ctrlB, _ := syncEffectBuild(t, homeB, workspace, rec)
	if !strings.Contains(strings.Join(syncSkillNames(ctrlB.AllSkills()), ","), "synced-skill") {
		t.Fatalf("AllSkills in the second home = %v, want synced-skill", syncSkillNames(ctrlB.AllSkills()))
	}
	if !strings.Contains(strings.Join(ctrlB.ConfiguredMCPNames(), ","), "ops") {
		t.Fatalf("ConfiguredMCPNames in the second home = %v, want ops", ctrlB.ConfiguredMCPNames())
	}

	if prefixA != prefixB {
		t.Fatalf("cache-boundary: a sync apply perturbed the prefix composition:\nfirst diff site: %q", firstDivergence(prefixA, prefixB))
	}
}

func syncUseHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("REASONIX_HOME", dir)
}

func syncSkillNames(skills []skill.Skill) []string {
	out := make([]string, 0, len(skills))
	for _, sk := range skills {
		out = append(out, sk.Name)
	}
	return out
}
