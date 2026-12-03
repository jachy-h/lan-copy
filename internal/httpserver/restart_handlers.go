package httpserver

import (
	"encoding/json"
	"net/http"
	"regexp"
)

var restartTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	if !validLocalActionRequest(r, "restart") {
		writeError(w, http.StatusForbidden, "请在运行 Lan Copy 的电脑上从本机页面发起重启")
		return
	}
	var input struct {
		Token        string `json:"token"`
		Confirmation string `json:"confirmation"`
		Uploads      *int   `json:"uploads"`
		Downloads    *int   `json:"downloads"`
	}
	if r.ContentLength != 0 {
		r.Body = http.MaxBytesReader(w, r.Body, 2048)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || ensureJSONEnd(decoder) != nil {
			writeError(w, http.StatusBadRequest, "重启请求数据无效")
			return
		}
	}
	if !restartTokenPattern.MatchString(input.Token) {
		writeError(w, http.StatusBadRequest, "重启标识无效")
		return
	}
	if input.Confirmation != "" && input.Confirmation != shutdownConfirmation {
		writeError(w, http.StatusBadRequest, "确认信息不匹配")
		return
	}
	if (input.Uploads == nil) != (input.Downloads == nil) || (input.Uploads != nil && (*input.Uploads < 0 || *input.Downloads < 0)) {
		writeError(w, http.StatusBadRequest, "重启传输计数无效")
		return
	}
	var expected *transferCounts
	if input.Uploads != nil {
		expected = &transferCounts{Uploads: *input.Uploads, Downloads: *input.Downloads}
	}
	counts, started, duplicate := s.requestShutdownWith("restart", input.Token, "cli", input.Confirmation == shutdownConfirmation, expected)
	if duplicate {
		writeJSON(w, http.StatusAccepted, map[string]any{
			"status": "restarting", "restartID": input.Token,
			"uploads": counts.Uploads, "downloads": counts.Downloads,
		})
		return
	}
	if !started {
		kind, _ := s.shutdownState()
		if kind != "" {
			writeError(w, http.StatusConflict, "服务正在关闭或重启，请等待完成")
			return
		}
		message := "仍有文件传输正在进行。确认强制重启可能中断这些传输。"
		if expected != nil && *expected != counts {
			message = "文件传输数量已变化，请核对最新数量后再次确认。"
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":                message,
			"uploads":              counts.Uploads,
			"downloads":            counts.Downloads,
			"requiresConfirmation": true,
		})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "restarting", "restartID": input.Token,
		"uploads": counts.Uploads, "downloads": counts.Downloads,
	})
}
