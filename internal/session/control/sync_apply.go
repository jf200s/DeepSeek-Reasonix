package control

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"reasonix/internal/contract/config"
	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/ext/skill"
)

// SyncApply applies exported entities into this machine's config, one item at
// a time: every item carries the fingerprint the target showed when the caller
// inventoried it, and a target that no longer matches is left alone rather
// than overwritten on a stale reading.
func (c *Controller) SyncApply(req SyncApplyRequest) (SyncApplyResult, error) {
	cat, ok := ParseSyncCategory(req.Category)
	if !ok {
		return SyncApplyResult{}, ErrSyncBadCategory
	}
	result := SyncApplyResult{Category: string(cat), Items: make([]SyncApplyItemResult, 0, len(req.Items))}
	for _, item := range req.Items {
		var res SyncApplyItemResult
		switch cat {
		case SyncProvider:
			res = c.syncApplyProvider(item)
		case SyncSkill:
			res = c.syncApplySkill(item)
		case SyncMcp:
			res = c.syncApplyMCP(item)
		case SyncPlugin:
			res = c.syncApplyPlugin(item)
		}
		result.Items = append(result.Items, res)
	}
	return result, nil
}

// syncGate is the pre-write check every category shares: the target as it is
// right now, against the reading the caller based its decision on.
func syncGate(item SyncApplyItem, target SyncItem, targetExists bool) SyncApplyItemResult {
	if !targetExists && item.ExpectedFingerprint != "" {
		// The caller inventoried a target that has since disappeared.
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusSkipped, Cause: SyncCauseStale}
	}
	if targetExists && target.Fingerprint != item.ExpectedFingerprint {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusSkipped, Cause: SyncCauseStale}
	}
	if targetExists && target.Fingerprint == item.Payload.Fingerprint {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusUpdated, Cause: SyncCauseUnchanged}
	}
	switch item.Decision {
	case SyncDecisionOverwrite, SyncDecisionSkip:
	case "":
		item.Decision = SyncDecisionOverwrite
	default:
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed,
			Detail: fmt.Sprintf("decision %q is not one of %s", item.Decision, []string{SyncDecisionOverwrite, SyncDecisionSkip})}
	}
	if targetExists && item.Decision == SyncDecisionSkip {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusSkipped, Cause: SyncCauseSkippedByUser}
	}
	return SyncApplyItemResult{}
}

func syncFailed(item SyncApplyItem, err error) SyncApplyItemResult {
	return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: err.Error()}
}

// syncApplyProvider upserts one provider into the user config file and stores
// its credential when the payload carries one. The write reuses the edit path
// every provider panel uses.
func (c *Controller) syncApplyProvider(item SyncApplyItem) SyncApplyItemResult {
	if item.Payload.Provider == nil {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: "payload carries no provider entry"}
	}
	path := config.UserConfigPath()
	if strings.TrimSpace(path) == "" {
		return syncFailed(item, fmt.Errorf("cannot resolve the user config path"))
	}
	current, exists, err := syncUserProviderEntry(path, item.Payload.ID)
	if err != nil {
		return syncFailed(item, err)
	}
	if blocked := syncGate(item, syncProviderTargetItem(current, exists), exists); blocked.Status != "" {
		return blocked
	}
	entry := item.Payload.Provider.Entry
	if entry.Name == "" {
		entry.Name = item.Payload.ID
	}
	if strings.TrimSpace(item.Payload.Provider.Credential) != "" && strings.TrimSpace(entry.APIKeyEnv) == "" {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: "a credential arrived but the entry names no credential slot"}
	}
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg := config.LoadForEdit(path)
	if err := cfg.UpsertProvider(entry); err != nil {
		return syncFailed(item, err)
	}
	if err := cfg.SaveTo(path); err != nil {
		return syncFailed(item, err)
	}
	if credential := strings.TrimSpace(item.Payload.Provider.Credential); credential != "" {
		if _, err := config.SetCredential(entry.APIKeyEnv, credential); err != nil {
			return syncFailed(item, err)
		}
	}
	status := SyncStatusApplied
	if exists {
		status = SyncStatusUpdated
	}
	return SyncApplyItemResult{ID: item.Payload.ID, Status: status}
}

func syncProviderTargetItem(e config.ProviderEntry, exists bool) SyncItem {
	if !exists {
		return SyncItem{}
	}
	return SyncItem{ID: e.Name, Fingerprint: syncProviderFingerprint(e)}
}

func syncUserProviderEntry(path, name string) (config.ProviderEntry, bool, error) {
	declarations, err := config.InspectConfigFileDeclarations(path)
	if err != nil {
		return config.ProviderEntry{}, false, err
	}
	declared := slices.Contains(declarations.ProviderNames, name)
	cfg := config.LoadForEditWithoutCredentials(path)
	for i := range cfg.Providers {
		if cfg.Providers[i].Name == name {
			return cfg.Providers[i], true, nil
		}
	}
	if declared {
		return config.ProviderEntry{}, false, fmt.Errorf("provider %q is declared in the user config but did not load", name)
	}
	return config.ProviderEntry{}, false, nil
}

// syncApplySkill writes the skill through the session's own skill store, so a
// synced skill is usable at once and follows the same builtin-refusal and
// scope-match rules authoring always had.
func (c *Controller) syncApplySkill(item SyncApplyItem) SyncApplyItemResult {
	if item.Payload.Skill == nil {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: "payload carries no skill content"}
	}
	w := c.skills.writer()
	if w == nil {
		return syncFailed(item, fmt.Errorf("no writable skill store in this session"))
	}
	existing, exists := w.Read(item.Payload.ID)
	target := SyncItem{ID: item.Payload.ID}
	if exists && existing.Path != "" && existing.Path != "(builtin)" {
		if content, err := os.ReadFile(existing.Path); err == nil {
			target.Fingerprint = syncContentFingerprint(content)
		}
	}
	if blocked := syncGate(item, target, exists); blocked.Status != "" {
		return blocked
	}
	scope := skill.Scope(item.Payload.Scope)
	if scope != skill.ScopeGlobal && scope != skill.ScopeCustom {
		scope = skill.ScopeGlobal
	}
	if exists {
		if err := w.UpdateContent(item.Payload.ID, scope, item.Payload.Skill.Content); err != nil {
			return syncFailed(item, err)
		}
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusUpdated}
	}
	if _, err := w.CreateWithContent(item.Payload.ID, scope, item.Payload.Skill.Content); err != nil {
		return syncFailed(item, err)
	}
	return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusApplied}
}

// syncApplyMCP persists one entry through ImportMCPEntries, the same path a
// panel import uses: config write first, live connection best-effort, so a
// server that cannot start this session still lands in config.
func (c *Controller) syncApplyMCP(item SyncApplyItem) SyncApplyItemResult {
	if item.Payload.Mcp == nil {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: "payload carries no MCP entry"}
	}
	path := config.UserConfigPath()
	current, exists, err := syncUserMCPEntry(path, item.Payload.ID)
	if err != nil {
		return syncFailed(item, err)
	}
	target := SyncItem{ID: item.Payload.ID}
	if exists {
		target.Fingerprint = syncMCPFingerprint(current)
	}
	if blocked := syncGate(item, target, exists); blocked.Status != "" {
		return blocked
	}
	entry := item.Payload.Mcp.Entry
	if entry.Name == "" {
		entry.Name = item.Payload.ID
	}
	if _, _, _, _, _, _, err := c.ImportMCPEntries([]config.PluginEntry{entry}); err != nil {
		return syncFailed(item, err)
	}
	status := SyncStatusApplied
	if exists {
		status = SyncStatusUpdated
	}
	return SyncApplyItemResult{ID: item.Payload.ID, Status: status}
}

func syncUserMCPEntry(path, name string) (config.PluginEntry, bool, error) {
	if strings.TrimSpace(path) == "" {
		return config.PluginEntry{}, false, nil
	}
	cfg := config.LoadForEditWithoutCredentials(path)
	for i := range cfg.Plugins {
		if cfg.Plugins[i].Name == name {
			return cfg.Plugins[i], true, nil
		}
	}
	return config.PluginEntry{}, false, nil
}

// syncApplyPlugin unpacks the payload's files into this home's managed plugin
// root and republishes the state entry. A linked install elsewhere on the
// machine is never touched: the managed root is the only thing a sync replaces.
func (c *Controller) syncApplyPlugin(item SyncApplyItem) SyncApplyItemResult {
	if item.Payload.Plugin == nil {
		return SyncApplyItemResult{ID: item.Payload.ID, Status: SyncStatusFailed, Detail: "payload carries no plugin package"}
	}
	name := item.Payload.ID
	if !pluginpkg.IsValidName(name) {
		return syncFailed(item, fmt.Errorf("invalid plugin name %q", name))
	}
	if item.Payload.Plugin.Digest != syncPluginDigest(item.Payload.Plugin.Files) {
		return syncFailed(item, fmt.Errorf("package digest does not match its files"))
	}
	home := config.ReasonixHomeDir()
	current, exists, err := syncPluginTarget(home, name)
	if err != nil {
		return syncFailed(item, err)
	}
	if blocked := syncGate(item, current, exists); blocked.Status != "" {
		return blocked
	}
	managed := pluginpkg.InstallRoot(home, name)
	if _, err := os.Lstat(managed); err == nil {
		if err := os.RemoveAll(managed); err != nil {
			return syncFailed(item, err)
		}
	}
	if err := syncWritePluginFiles(managed, item.Payload.Plugin.Files); err != nil {
		return syncFailed(item, err)
	}
	pkg, _, err := pluginpkg.ParseDir(managed)
	if err != nil {
		_ = os.RemoveAll(managed)
		return syncFailed(item, err)
	}
	installed := pluginpkg.InstalledPlugin{
		Name:         name,
		Root:         pluginpkg.RelativeRoot(home, managed),
		Version:      firstSyncNonEmpty(pkg.Manifest.Version, item.Payload.Plugin.Version),
		Description:  pkg.Manifest.Description,
		ManifestKind: pkg.ManifestKind,
		Enabled:      true,
	}
	validate := func() error {
		files, err := syncPluginFiles(managed)
		if err != nil {
			return err
		}
		if syncPluginDigest(files) != item.Payload.Plugin.Digest {
			return fmt.Errorf("written package content differs from the synced payload")
		}
		return nil
	}
	if err := pluginpkg.UpsertValidated(home, installed, validate); err != nil {
		return syncFailed(item, err)
	}
	status := SyncStatusApplied
	if exists {
		status = SyncStatusUpdated
	}
	return SyncApplyItemResult{ID: item.Payload.ID, Status: status}
}

func syncPluginTarget(home, name string) (SyncItem, bool, error) {
	st, err := pluginpkg.LoadState(home)
	if err != nil {
		return SyncItem{}, false, err
	}
	for _, p := range st.Plugins {
		if p.Name != name {
			continue
		}
		item := SyncItem{ID: p.Name}
		if files, err := syncPluginFiles(pluginpkg.ResolveRoot(home, p.Root)); err == nil {
			item.Fingerprint = syncPluginDigest(files)
		}
		return item, true, nil
	}
	return SyncItem{}, false, nil
}

func syncWritePluginFiles(root string, files []SyncPluginFile) error {
	for _, f := range files {
		rel, ok := syncPluginPath(f.Path)
		if !ok {
			return fmt.Errorf("file path %q is not inside the package", f.Path)
		}
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return fmt.Errorf("file %s: %w", rel, err)
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func firstSyncNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
