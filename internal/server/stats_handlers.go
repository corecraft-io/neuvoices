package server

import (
	"net/http"

	"github.com/zeromicro/go-zero/core/logx"

	pb "github.com/corecraft-io/neuvoices/gen/go/neuvoices/v1"
)

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	n, err := s.stats.PageViews(r.Context())
	if err != nil {
		logx.Errorf("读取访问统计失败: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "读取访问统计失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeProto(w, http.StatusOK, &pb.SiteStatsResponse{PageViews: n})
}

func (s *Server) handleVisit(w http.ResponseWriter, r *http.Request) {
	n, err := s.stats.IncrementPageViews(r.Context())
	if err != nil {
		logx.Errorf("更新访问统计失败: %v", err)
		writeError(w, http.StatusInternalServerError, "INTERNAL", "更新访问统计失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeProto(w, http.StatusOK, &pb.SiteStatsResponse{PageViews: n})
}
