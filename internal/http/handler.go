package http

import (
	"context"
	"encoding/json"
	stdhttp "net/http"
)

// Collector 定义 HTTP 层依赖的最小采集能力。
type Collector interface {
	CollectOne(ctx context.Context, typ, bookID, chapterID string) error
}

type collectRequest struct {
	Type      string `json:"type"`
	BookID    string `json:"book_id"`
	ChapterID string `json:"chapter_id"`
}

type collectResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

// NewHandler 返回用于触发采集任务的 HTTP 路由。
func NewHandler(collector Collector) stdhttp.Handler {
	mux := stdhttp.NewServeMux()
	mux.HandleFunc("/collect", handleCollect(collector))
	return mux
}

func handleCollect(collector Collector) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		// 当前接口只接受 POST，避免 GET 被误用为有副作用操作。
		if r.Method != stdhttp.MethodPost {
			writeJSON(w, stdhttp.StatusMethodNotAllowed, collectResponse{Success: false, Message: "method not allowed"})
			return
		}
		var req collectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, stdhttp.StatusBadRequest, collectResponse{Success: false, Message: "invalid json"})
			return
		}
		if req.Type == "" {
			writeJSON(w, stdhttp.StatusBadRequest, collectResponse{Success: false, Message: "type is required"})
			return
		}
		if req.BookID == "" {
			writeJSON(w, stdhttp.StatusBadRequest, collectResponse{Success: false, Message: "book_id is required"})
			return
		}
		if err := collector.CollectOne(r.Context(), req.Type, req.BookID, req.ChapterID); err != nil {
			writeJSON(w, stdhttp.StatusInternalServerError, collectResponse{Success: false, Message: err.Error()})
			return
		}
		writeJSON(w, stdhttp.StatusOK, collectResponse{Success: true})
	}
}

func writeJSON(w stdhttp.ResponseWriter, status int, resp collectResponse) {
	// 统一响应格式，调用方只需检查 HTTP 状态码和 success 字段。
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}
