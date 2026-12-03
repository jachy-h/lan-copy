package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"lan-copy/internal/plugin"
)

func (s *Server) pluginSettingsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPut && !validLocalActionRequest(r, "plugins") {
		writeError(w, http.StatusForbidden, "请在运行 Lan Copy 的电脑上修改插件网络设置")
		return
	}
	if r.Method == http.MethodPut {
		var settings plugin.Settings
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&settings); err != nil {
			writeError(w, http.StatusBadRequest, "插件网络设置格式无效")
			return
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "插件网络设置格式无效")
			return
		}
		if err := plugin.ValidateSettings(settings); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		settings.AppliedFingerprint = s.pluginApplied
		if err := plugin.SaveSettings(s.dataDir, settings); err != nil {
			writeError(w, http.StatusInternalServerError, "无法保存插件网络设置")
			return
		}
	}
	saved, found, err := plugin.LoadSettings(s.dataDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取插件网络设置")
		return
	}
	config := saved
	if !found {
		config = s.pluginSettings
		config.AppliedFingerprint = ""
	}
	response := map[string]any{
		"config":           config,
		"effective":        s.pluginSettings,
		"pendingRestart":   found && config.Fingerprint() != s.pluginSettings.Fingerprint(),
		"runtimeAvailable": s.plugins != nil,
	}
	if !isLocalRequest(r) {
		response["editable"] = false
		response["reason"] = "仅运行 Lan Copy 的电脑可以修改。"
	} else {
		response["editable"] = true
	}
	writeJSON(w, http.StatusOK, response)
}
