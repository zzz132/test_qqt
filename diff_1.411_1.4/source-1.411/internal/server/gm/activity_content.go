package gm

import (
	"encoding/json"
	"io"
	"net/http"
	"qqtang/internal/game/activitycontent"
	"strings"
)

func WithActivityContentRoot(root string) Option {
	return func(server *Server) error {
		store, err := activitycontent.NewStore(root)
		if err != nil {
			return err
		}
		server.activityContent = store
		return nil
	}
}
func (server *Server) ActivityContent() *activitycontent.Store { return server.activityContent }

// RegisterActivityContentRoutes must receive the authenticated GM mux and the
// outer mux separately. Public routes are GET-only immutable data resources.
func (server *Server) RegisterActivityContentRoutes(authenticated, public *http.ServeMux) {
	authenticated.HandleFunc("/gm/api/activity-content", server.handleActivityContent)
	authenticated.HandleFunc("/gm/api/activity-content/edit", server.handleContentEdit)
	authenticated.HandleFunc("/gm/api/activity-content/preview", server.handleContentPreview)
	authenticated.HandleFunc("/gm/api/activity-content/publish", server.handleActivityContentPublish)
	authenticated.HandleFunc("/gm/api/activity-content/options", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(405)
			return
		}
		writeJSON(w, 200, map[string]any{"categories": activitycontent.Categories, "talents": activitycontent.Talents(), "min_id": activitycontent.MinItemID, "max_id": activitycontent.MaxItemID})
	})
	public.HandleFunc("/content/activities/", server.handlePublicActivityContent)
}
func (server *Server) handleActivityContent(w http.ResponseWriter, r *http.Request) {
	if server.activityContent == nil {
		writeError(w, 503, "活动资源存储尚未配置")
		return
	}
	switch r.Method {
	case http.MethodGet:
		history, err := server.activityContent.History()
		if err != nil {
			writeError(w, 500, "读取资源历史失败")
			return
		}
		writeJSON(w, 200, struct {
			Current *activitycontent.Release  `json:"current"`
			History []activitycontent.Release `json:"history"`
		}{server.activityContent.Current(), history})
	case http.MethodPost:
		if r.Header.Get("Content-Type") != "application/zip" {
			writeError(w, 400, "请选择ZIP资源包")
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, activitycontent.MaxUploadBytes))
		if err != nil {
			writeError(w, 400, "资源包读取失败或超过64MB")
			return
		}
		release, err := server.activityContent.Upload(data, server.historyActor(), func(id uint16) bool { _, ok := server.itemByID[uint32(id)]; return ok })
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		writeJSON(w, 201, release)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func (server *Server) handleActivityContentPublish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	if server.activityContent == nil {
		writeError(w, 503, "活动资源存储尚未配置")
		return
	}
	var input struct {
		Version string `json:"version"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	if server.onlineUsers != nil && len(server.onlineUsers()) != 0 {
		writeError(w, 409, "请先停服维护并等待所有玩家退出，再发布资源。")
		return
	}
	release, err := server.activityContent.Publish(input.Version)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, release)
}
func (server *Server) handlePublicActivityContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(405)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if server.activityContent == nil {
		w.WriteHeader(503)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/content/activities/")
	if name == "current.json" {
		w.Header().Set("Cache-Control", "no-store")
		current := server.activityContent.Current()
		if current == nil {
			w.WriteHeader(204)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(current.Manifest)
		}
		return
	}
	version, resource, ok := strings.Cut(name, "/")
	current := server.activityContent.Current()
	// The launcher only requests the current published version. Existing local
	// releases remain usable; a publication during download causes a clean retry.
	if !ok || current == nil || version != current.Manifest.Version {
		http.NotFound(w, r)
		return
	}
	var expected *activitycontent.File
	for i := range current.Manifest.Files {
		if current.Manifest.Files[i].Path == resource {
			expected = &current.Manifest.Files[i]
			break
		}
	}
	if expected == nil {
		http.NotFound(w, r)
		return
	}
	data, err := server.activityContent.ReadFile(version, resource)
	if err != nil || activitycontent.Hash(data) != expected.SHA256 {
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+expected.SHA256+`"`)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
