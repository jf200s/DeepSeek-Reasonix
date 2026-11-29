package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"reasonix/internal/contract/config"
	"reasonix/internal/ext/pluginpkg"
)

// SyncCategory names one family of machine-level config entities a sync may
// carry between two Reasonix homes.
type SyncCategory string

const (
	SyncProvider SyncCategory = "provider"
	SyncSkill    SyncCategory = "skill"
	SyncMcp      SyncCategory = "mcp"
	SyncPlugin   SyncCategory = "plugin"
)

// syncCategories is the canonical order every listing and result keeps.
var syncCategories = []SyncCategory{SyncProvider, SyncSkill, SyncMcp, SyncPlugin}

// ParseSyncCategory accepts the wire spelling of one category.
func ParseSyncCategory(raw string) (SyncCategory, bool) {
	for _, cat := range syncCategories {
		if string(cat) == strings.TrimSpace(raw) {
			return cat, true
		}
	}
	return "", false
}

// ErrSyncBadCategory and ErrSyncUnknownItem are the request-level refusals a
// frontend must tell apart from an apply/export that failed on the machine.
var (
	ErrSyncBadCategory = errors.New("sync: unknown category")
	ErrSyncUnknownItem = errors.New("sync: no such item")
)

// Decision and outcome identities. Status says what became of one item; Cause
// is a closed set a frontend branches on, never prose.
const (
	SyncDecisionOverwrite = "overwrite"
	SyncDecisionSkip      = "skip"

	SyncStatusApplied = "applied"
	SyncStatusUpdated = "updated"
	SyncStatusSkipped = "skipped"
	SyncStatusFailed  = "failed"

	SyncCauseStale         = "stale"
	SyncCauseSkippedByUser = "skipped_by_user"
	SyncCauseUnchanged     = "unchanged"
)

// SyncInventory is the machine's listing of everything a sync may carry.
type SyncInventory struct {
	Categories []SyncCategoryView `json:"categories"`
}

type SyncCategoryView struct {
	Category string     `json:"category"`
	Items    []SyncItem `json:"items"`
}

type SyncItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	Fingerprint   string `json:"fingerprint"`
	Summary       string `json:"summary"`
	HasCredential bool   `json:"hasCredential"`
}

type SyncExportRequest struct {
	Category           string   `json:"category"`
	IDs                []string `json:"ids"`
	IncludeCredentials bool     `json:"includeCredentials"`
}

type SyncExportPayload struct {
	Category string            `json:"category"`
	Items    []SyncItemPayload `json:"items"`
}

// SyncItemPayload is one exported entity. Exactly one of the four sections is
// non-nil, and it is the one its category names.
type SyncItemPayload struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Scope       string               `json:"scope"`
	Fingerprint string               `json:"fingerprint"`
	Provider    *SyncProviderPayload `json:"provider,omitempty"`
	Skill       *SyncSkillPayload    `json:"skill,omitempty"`
	Mcp         *SyncMcpPayload      `json:"mcp,omitempty"`
	Plugin      *SyncPluginPayload   `json:"plugin,omitempty"`
}

type SyncProviderPayload struct {
	Entry      config.ProviderEntry `json:"entry"`
	Credential string               `json:"credential,omitempty"`
}

// SyncSkillPayload carries the skill's whole file, frontmatter included; name,
// scope and id ride SyncItemPayload.
type SyncSkillPayload struct {
	Content string `json:"content"`
}

type SyncMcpPayload struct {
	Entry config.PluginEntry `json:"entry"`
}

type SyncPluginPayload struct {
	Version string           `json:"version"`
	Digest  string           `json:"digest"`
	Files   []SyncPluginFile `json:"files"`
}

type SyncPluginFile struct {
	Path string `json:"path"`
	Data string `json:"data"`
}

type SyncApplyRequest struct {
	Category string          `json:"category"`
	Items    []SyncApplyItem `json:"items"`
}

type SyncApplyItem struct {
	Payload             SyncItemPayload `json:"payload"`
	Decision            string          `json:"decision"`
	ExpectedFingerprint string          `json:"expectedFingerprint"`
}

type SyncApplyResult struct {
	Category string                `json:"category"`
	Items    []SyncApplyItemResult `json:"items"`
}

type SyncApplyItemResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Cause  string `json:"cause,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// syncProviderFingerprint digests the entry's persisted configuration, leaving
// out the credential slot: a key moving between machines must not make two
// identical setups look different. JSON of the snapshot is deterministic —
// struct order and sorted map keys — so both ends compute the same digest.
func syncProviderFingerprint(e config.ProviderEntry) string {
	snap := config.ProviderEntryConfigSnapshot(e)
	snap.APIKeyEnv = ""
	return syncJSONFingerprint(snap)
}

// syncMCPFingerprint digests the entry's exported fields. Source is tagged off
// the wire on PluginEntry itself, so a user entry and the same entry re-saved
// under another source spell identically.
func syncMCPFingerprint(e config.PluginEntry) string {
	return syncJSONFingerprint(e)
}

func syncJSONFingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// syncPluginDigest is the tree digest of a package's collected files: per-file
// digests of a path-sorted list, hashed again. It travels with the payload, so
// what the receiver writes is checkable against what the sender inventoried.
func syncPluginDigest(files []SyncPluginFile) string {
	type fileDigest struct {
		Path   string `json:"path"`
		Digest string `json:"digest"`
	}
	list := make([]fileDigest, 0, len(files))
	for _, f := range files {
		sum := sha256.Sum256([]byte(f.Data))
		list = append(list, fileDigest{Path: f.Path, Digest: hex.EncodeToString(sum[:])})
	}
	return syncJSONFingerprint(list)
}

// syncPluginPath validates one relative file path out of a payload: portable
// slashes, inside the package root. Mirrors the manifest path contract in
// pluginpkg, which does not export it.
func syncPluginPath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	if trimmed == "" || path.IsAbs(normalized) || strings.Contains(normalized, "\x00") {
		return "", false
	}
	cleaned := path.Clean(normalized)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

// syncPluginSizeLimit caps one package's raw bytes at the same ceiling the zip
// export enforces, so a payload this build would refuse to pack is refused to
// unpack as well.
const syncPluginSizeLimit = pluginpkg.ExportSizeLimit
