package gateway

import (
	"context"
	"time"
)

// externalImportInterval 是外部 Thread 扫描的节流间隔（ADR 0008）：
// 启动后首个列表请求触发一次；之后 30 秒内不重复。页面重新可见 / WS 重连时
// 前端本来就会重新拉列表，自然触发下一轮扫描。
const externalImportInterval = 30 * time.Second

// maybeStartExternalImport 在后台触发一次外部 Codex Thread 扫描（不阻塞本次请求）。
func (s *Server) maybeStartExternalImport() {
	if s.externalImporter == nil {
		return
	}
	now := time.Now()
	s.externalImportMu.Lock()
	if !s.externalImportLast.IsZero() && now.Sub(s.externalImportLast) < externalImportInterval {
		s.externalImportMu.Unlock()
		return
	}
	s.externalImportLast = now
	imp := s.externalImporter
	s.externalImportMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		res, err := imp.Scan(ctx)
		if err != nil || res.Skipped {
			// 失败日志由 importer 自己按 key 去重；这里不重复打。
			return
		}
		if len(res.Imported) > 0 || len(res.MarkedMissing) > 0 || len(res.ClearedMissing) > 0 {
			s.BroadcastConversationsChanged()
		}
	}()
}
