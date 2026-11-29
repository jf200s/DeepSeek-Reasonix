package control

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"reasonix/internal/contract/config"
	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/ext/skill"
)

// syncEntity is one machine-level entity as inventory lists it and as export
// packs it. The listing is cheap and always available; the payload is built
// only for the items an export asked for.
type syncEntity struct {
	item   SyncItem
	export func(includeCredentials bool) (SyncItemPayload, error)
}

// SyncInventory lists the machine-level config entities of the asked
// categories — every category when the slice is empty. Only entities a caller
// may export and apply appear: user-config providers, global and custom skills,
// user-owned MCP entries, installed plugin packages.
func (c *Controller) SyncInventory(categories []SyncCategory) (SyncInventory, error) {
	cats, err := normalizeSyncCategories(categories)
	if err != nil {
		return SyncInventory{}, err
	}
	inv := SyncInventory{Categories: []SyncCategoryView{}}
	for _, cat := range cats {
		entities, err := c.syncEntities(cat)
		if err != nil {
			return SyncInventory{}, err
		}
		items := make([]SyncItem, 0, len(entities))
		for _, e := range entities {
			items = append(items, e.item)
		}
		inv.Categories = append(inv.Categories, SyncCategoryView{Category: string(cat), Items: items})
	}
	return inv, nil
}

// SyncExport packs the asked entities of one category. Empty IDs exports them
// all; an ID nothing on this machine answers to is a request-level refusal,
// not an empty payload.
func (c *Controller) SyncExport(req SyncExportRequest) (SyncExportPayload, error) {
	cat, ok := ParseSyncCategory(req.Category)
	if !ok {
		return SyncExportPayload{}, ErrSyncBadCategory
	}
	entities, err := c.syncEntities(cat)
	if err != nil {
		return SyncExportPayload{}, err
	}
	wanted, err := selectSyncEntities(entities, req.IDs)
	if err != nil {
		return SyncExportPayload{}, err
	}
	items := make([]SyncItemPayload, 0, len(wanted))
	for _, e := range wanted {
		payload, err := e.export(req.IncludeCredentials)
		if err != nil {
			return SyncExportPayload{}, err
		}
		items = append(items, payload)
	}
	return SyncExportPayload{Category: string(cat), Items: items}, nil
}

func normalizeSyncCategories(categories []SyncCategory) ([]SyncCategory, error) {
	if len(categories) == 0 {
		return slices.Clone(syncCategories), nil
	}
	out := make([]SyncCategory, 0, len(categories))
	for _, cat := range categories {
		if !slices.Contains(syncCategories, cat) {
			return nil, fmt.Errorf("%w: %s", ErrSyncBadCategory, cat)
		}
		if !slices.Contains(out, cat) {
			out = append(out, cat)
		}
	}
	return out, nil
}

func selectSyncEntities(entities []syncEntity, ids []string) ([]syncEntity, error) {
	if len(ids) == 0 {
		return entities, nil
	}
	byID := make(map[string]syncEntity, len(entities))
	for _, e := range entities {
		byID[e.item.ID] = e
	}
	out := make([]syncEntity, 0, len(ids))
	for _, id := range ids {
		e, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrSyncUnknownItem, id)
		}
		out = append(out, e)
	}
	return out, nil
}

// syncEntities collects one category in its canonical (id-sorted) order.
func (c *Controller) syncEntities(cat SyncCategory) ([]syncEntity, error) {
	var entities []syncEntity
	var err error
	switch cat {
	case SyncProvider:
		entities, err = c.syncProviderEntities()
	case SyncSkill:
		entities, err = c.syncSkillEntities()
	case SyncMcp:
		entities, err = c.syncMCPEntities()
	case SyncPlugin:
		entities, err = c.syncPluginEntities()
	default:
		return nil, fmt.Errorf("%w: %s", ErrSyncBadCategory, cat)
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entities, func(a, b syncEntity) int { return strings.Compare(a.item.ID, b.item.ID) })
	return entities, nil
}

// syncProviderEntities lists the providers the user config file itself
// declares. The edit loader merges built-in defaults back in, so the declared
// names from the file are what separates a user's entry from the stand-ins a
// fresh install ships; project reasonix.toml providers never reach here.
func (c *Controller) syncProviderEntities() ([]syncEntity, error) {
	path := config.UserConfigPath()
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	declarations, err := config.InspectConfigFileDeclarations(path)
	if err != nil {
		return nil, err
	}
	declared := make(map[string]bool, len(declarations.ProviderNames))
	for _, name := range declarations.ProviderNames {
		declared[name] = true
	}
	cfg := config.LoadForEditWithoutCredentials(path)
	out := make([]syncEntity, 0, len(cfg.Providers))
	for i := range cfg.Providers {
		e := cfg.Providers[i]
		if !declared[e.Name] {
			continue
		}
		out = append(out, syncEntity{
			item: SyncItem{
				ID:            e.Name,
				Name:          e.Name,
				Scope:         "user",
				Fingerprint:   syncProviderFingerprint(e),
				Summary:       strings.TrimSpace(e.Kind + " · " + e.BaseURL),
				HasCredential: config.CredentialIsSet(e.APIKeyEnv),
			},
			export: func(includeCredentials bool) (SyncItemPayload, error) {
				payload := SyncItemPayload{
					ID:          e.Name,
					Name:        e.Name,
					Scope:       "user",
					Fingerprint: syncProviderFingerprint(e),
					Provider:    &SyncProviderPayload{Entry: config.ProviderEntryConfigSnapshot(e)},
				}
				if includeCredentials && e.APIKeyEnv != "" {
					if res := config.ResolveCredentialForRootGlobalFirst(c.workspaceRoot, e.APIKeyEnv); res.Set {
						payload.Provider.Credential = res.Value
					}
				}
				return payload, nil
			},
		})
	}
	return out, nil
}

// syncSkillEntities lists the user's own skills at machine level: global and
// custom scopes, excluding built-ins, project skills and package-provided
// ones — the same ownership rule RemoveSkill follows.
func (c *Controller) syncSkillEntities() ([]syncEntity, error) {
	out := make([]syncEntity, 0)
	for _, sk := range c.AllSkills() {
		if sk.Scope != skill.ScopeGlobal && sk.Scope != skill.ScopeCustom {
			continue
		}
		if sk.Plugin != "" || sk.Path == "" || sk.Path == "(builtin)" {
			continue
		}
		content, err := os.ReadFile(sk.Path)
		fingerprint := ""
		if err == nil {
			fingerprint = syncContentFingerprint(content)
		}
		sk := sk
		out = append(out, syncEntity{
			item: SyncItem{
				ID:          sk.Name,
				Name:        sk.Name,
				Scope:       string(sk.Scope),
				Fingerprint: fingerprint,
				Summary:     sk.Description,
			},
			export: func(includeCredentials bool) (SyncItemPayload, error) {
				content, err := os.ReadFile(sk.Path)
				if err != nil {
					return SyncItemPayload{}, fmt.Errorf("sync export skill %q: %w", sk.Name, err)
				}
				return SyncItemPayload{
					ID:          sk.Name,
					Name:        sk.Name,
					Scope:       string(sk.Scope),
					Fingerprint: syncContentFingerprint(content),
					Skill:       &SyncSkillPayload{Content: string(content)},
				}, nil
			},
		})
	}
	return out, nil
}

// syncMCPEntities lists the MCP entries whose declaration belongs to this
// user — config.toml and its Claude-compat siblings — never a project's
// .mcp.json or a package's contribution, which a sync must not carry off.
func (c *Controller) syncMCPEntities() ([]syncEntity, error) {
	cfg, err := config.LoadForRootReadOnly(c.workspaceRoot)
	if err != nil {
		return nil, err
	}
	out := make([]syncEntity, 0, len(cfg.Plugins))
	for i := range cfg.Plugins {
		e := cfg.Plugins[i]
		if !e.Source.UserOwned() {
			continue
		}
		out = append(out, syncEntity{
			item: SyncItem{
				ID:          e.Name,
				Name:        e.Name,
				Scope:       "user",
				Fingerprint: syncMCPFingerprint(e),
				Summary:     syncMCPSummary(e),
			},
			export: func(includeCredentials bool) (SyncItemPayload, error) {
				return SyncItemPayload{
					ID:          e.Name,
					Name:        e.Name,
					Scope:       "user",
					Fingerprint: syncMCPFingerprint(e),
					Mcp:         &SyncMcpPayload{Entry: e},
				}, nil
			},
		})
	}
	return out, nil
}

func syncMCPSummary(e config.PluginEntry) string {
	if strings.TrimSpace(e.URL) != "" {
		return strings.TrimSpace(e.URL)
	}
	parts := append([]string{e.Command}, e.Args...)
	return strings.TrimSpace(strings.Join(parts, " "))
}

// syncPluginEntities lists installed plugin packages. The fingerprint digests
// the installed tree, so inventory and the exported payload agree on what is
// there without either side trusting a version string.
func (c *Controller) syncPluginEntities() ([]syncEntity, error) {
	home := config.ReasonixHomeDir()
	st, err := pluginpkg.LoadState(home)
	if err != nil {
		return nil, err
	}
	out := make([]syncEntity, 0, len(st.Plugins))
	for _, p := range st.Plugins {
		root := pluginpkg.ResolveRoot(home, p.Root)
		files, err := syncPluginFiles(root)
		fingerprint := ""
		if err == nil {
			fingerprint = syncPluginDigest(files)
		}
		p := p
		out = append(out, syncEntity{
			item: SyncItem{
				ID:          p.Name,
				Name:        p.Name,
				Scope:       "machine",
				Fingerprint: fingerprint,
				Summary:     p.Description,
			},
			export: func(includeCredentials bool) (SyncItemPayload, error) {
				files, err := syncPluginFiles(root)
				if err != nil {
					return SyncItemPayload{}, fmt.Errorf("sync export plugin %q: %w", p.Name, err)
				}
				return SyncItemPayload{
					ID:          p.Name,
					Name:        p.Name,
					Scope:       "machine",
					Fingerprint: syncPluginDigest(files),
					Plugin: &SyncPluginPayload{
						Version: p.Version,
						Digest:  syncPluginDigest(files),
						Files:   files,
					},
				}, nil
			},
		})
	}
	return out, nil
}

// syncPluginFiles collects the package tree as wire files: regular files only,
// VCS internals never, at the same byte ceiling the zip export enforces.
func syncPluginFiles(root string) ([]SyncPluginFile, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	var out []SyncPluginFile
	var total int64
	err = filepath.WalkDir(resolved, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if syncSkipPluginDir[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		total += int64(len(data))
		if total > syncPluginSizeLimit {
			return fmt.Errorf("package exceeds the %d MB sync limit", syncPluginSizeLimit>>20)
		}
		rel, err := filepath.Rel(resolved, p)
		if err != nil {
			return err
		}
		out = append(out, SyncPluginFile{
			Path: filepath.ToSlash(rel),
			Data: base64.StdEncoding.EncodeToString(data),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var syncSkipPluginDir = map[string]bool{".git": true, ".hg": true, ".svn": true}

func syncContentFingerprint(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
