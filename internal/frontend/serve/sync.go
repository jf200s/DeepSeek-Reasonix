package serve

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"reasonix/internal/ext/pluginpkg"
	"reasonix/internal/session/control"
)

// The sync refusals. A whole apply landing stale is a conflict, not a failure:
// nothing broke, the caller's reading is old.
const (
	codeSyncBadCategory     = "sync.bad_category"
	codeSyncUnknownItem     = "sync.unknown_item"
	codeSyncStaleTarget     = "sync.stale_target"
	codeSyncExportFailed    = "sync.export_failed"
	codeSyncApplyFailed     = "sync.apply_failed"
	codeSyncEditingDisabled = "sync.editing_disabled"
)

// maxSyncApplyBody bounds an apply body; plugin packages are arbitrary files
// that base64 adds a third to, at the same ceiling the zip export enforces.
const maxSyncApplyBody = pluginpkg.ExportSizeLimit/3*4 + 64<<10

func (s *Server) registerSyncRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /sync/inventory", s.syncInventory)
	mux.HandleFunc("POST /sync/export", s.syncExport)
	mux.HandleFunc("POST /sync/apply", s.syncApply)
}

// syncInventory answers the listing a sync orchestration diffs one machine
// against another with.
func (s *Server) syncInventory(w http.ResponseWriter, r *http.Request) {
	var cats []control.SyncCategory
	if raw := strings.TrimSpace(r.URL.Query().Get("categories")); raw != "" {
		for _, name := range strings.Split(raw, ",") {
			cat, ok := control.ParseSyncCategory(name)
			if !ok {
				refuse(w, http.StatusBadRequest, codeSyncBadCategory, "category is not one of provider, skill, mcp, plugin", nil)
				return
			}
			cats = append(cats, cat)
		}
	}
	inv, err := s.ctl().SyncInventory(cats)
	if err != nil {
		refuseSyncReadFailed(w, err)
		return
	}
	writeJSON(w, inv)
}

func (s *Server) syncExport(w http.ResponseWriter, r *http.Request) {
	var req control.SyncExportRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.IncludeCredentials && !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, codeSyncEditingDisabled, "exporting credentials is not enabled on this server", nil)
		return
	}
	payload, err := s.ctl().SyncExport(req)
	if err != nil {
		switch {
		case errors.Is(err, control.ErrSyncBadCategory):
			refuse(w, http.StatusBadRequest, codeSyncBadCategory, "category is not one of provider, skill, mcp, plugin", nil)
		case errors.Is(err, control.ErrSyncUnknownItem):
			refuse(w, http.StatusBadRequest, codeSyncUnknownItem, err.Error(), nil)
		default:
			refuseSyncReadFailed(w, err)
		}
		return
	}
	writeJSON(w, payload)
}

func (s *Server) syncApply(w http.ResponseWriter, r *http.Request) {
	// An apply writes providers, credentials, skills, MCP entries and plugin
	// packages: the machine's config, which only a granted host client may
	// change, the same as every other settings route.
	if !s.grants.at(r).providerEdit {
		refuse(w, http.StatusForbidden, codeSyncEditingDisabled, "applying synced config is not enabled on this server", nil)
		return
	}
	var req control.SyncApplyRequest
	if !decodeSyncBody(w, r, maxSyncApplyBody, &req) {
		return
	}
	result, err := s.ctl().SyncApply(req)
	if err != nil {
		if errors.Is(err, control.ErrSyncBadCategory) {
			refuse(w, http.StatusBadRequest, codeSyncBadCategory, "category is not one of provider, skill, mcp, plugin", nil)
			return
		}
		refuse(w, http.StatusInternalServerError, codeSyncApplyFailed, err.Error(), map[string]any{"detail": err.Error()})
		return
	}
	if len(result.Items) > 0 && syncAllStale(result.Items) {
		busy(w, codeSyncStaleTarget, "every target changed since the caller inventoried it", nil)
		return
	}
	writeJSON(w, result)
}

// syncAllStale reports whether an apply moved nothing because every target had
// moved first.
func syncAllStale(items []control.SyncApplyItemResult) bool {
	for _, item := range items {
		if item.Cause != control.SyncCauseStale {
			return false
		}
	}
	return true
}

// refuseSyncReadFailed answers a machine whose entities could not be listed or
// packed — one condition for both reads, whatever the category.
func refuseSyncReadFailed(w http.ResponseWriter, err error) {
	refuse(w, http.StatusInternalServerError, codeSyncExportFailed, err.Error(), map[string]any{"detail": err.Error()})
}

// decodeSyncBody is decodeBody with the caller's cap: a body whose size the
// route, not the package, decides.
func decodeSyncBody(w http.ResponseWriter, r *http.Request, limit int64, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		badBody(w)
		return false
	}
	return true
}
