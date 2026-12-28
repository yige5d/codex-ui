package threadimport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"codexui/backend/internal/codexpolicy"
)

// RolloutMeta 是从 rollout 文件里 best-effort 读出的会话设置。
//
// ADR 0008 的窄例外：历史转换走协议分页 API，不解析 rollout；只有协议
// `Thread` 不返回的 approval / sandbox（以及缺失的 model/effort）才从 rollout
// 的 session_meta / 最后一条 turn_context 里读一次，读不到就留空由调用方回落默认。
type RolloutMeta struct {
	ModelProvider  string
	ApprovalPolicy string
	SandboxPolicy  string
	Model          string
	Effort         string
}

// PermissionMode 把读到的两根轴折成规范的 `codex:<approval>:<sandbox>`；
// 任一轴缺失或不认识时返回空串（调用方按 CodexUI 默认权限档回落）。
func (m RolloutMeta) PermissionMode() string {
	if !codexpolicy.ValidApproval(m.ApprovalPolicy) || !codexpolicy.ValidSandbox(m.SandboxPolicy) {
		return ""
	}
	return codexpolicy.Encode(m.ApprovalPolicy, m.SandboxPolicy)
}

// ReadRolloutMeta 读取 rollout 文件里的元数据。文件缺失/损坏/无权限时返回空值（不报错）：
// 这是 best-effort 增强，不能因为读不到就阻止导入。
func ReadRolloutMeta(path string) RolloutMeta {
	var meta RolloutMeta
	path = strings.TrimSpace(path)
	if path == "" {
		return meta
	}
	f, err := os.Open(path)
	if err != nil {
		return meta
	}
	defer f.Close()
	_ = scanRolloutLines(f, func(line []byte) {
		// 便宜预筛：只解码两种元数据行。
		if !bytes.Contains(line, []byte(`"session_meta"`)) && !bytes.Contains(line, []byte(`"turn_context"`)) {
			return
		}
		var rec struct {
			Type    string `json:"type"`
			Payload struct {
				ModelProvider  string          `json:"model_provider"`
				ApprovalPolicy string          `json:"approval_policy"`
				SandboxPolicy  json.RawMessage `json:"sandbox_policy"`
				Model          string          `json:"model"`
				Effort         string          `json:"effort"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		switch rec.Type {
		case "session_meta":
			if v := strings.TrimSpace(rec.Payload.ModelProvider); v != "" {
				meta.ModelProvider = v
			}
		case "turn_context":
			if v := strings.TrimSpace(rec.Payload.ApprovalPolicy); v != "" {
				meta.ApprovalPolicy = v
			}
			if v := sandboxModeOf(rec.Payload.SandboxPolicy); v != "" {
				meta.SandboxPolicy = v
			}
			if v := strings.TrimSpace(rec.Payload.Model); v != "" {
				meta.Model = v
			}
			if v := strings.TrimSpace(rec.Payload.Effort); v != "" {
				meta.Effort = v
			}
		}
	})
	return meta
}

func sandboxModeOf(raw json.RawMessage) string {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Type)
	}
	return ""
}

// scanRolloutLines 逐行读取，单行超过 1MB 时丢弃该行（元数据行远小于这个上限，
// 而工具输出行可能很大）。用 bufio.Reader 避免 Scanner 的 ErrTooLong 提前结束。
func scanRolloutLines(r io.Reader, fn func([]byte)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	const maxLine = 1 << 20
	var buf []byte
	dropping := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			switch {
			case dropping:
			case len(buf)+len(chunk) > maxLine:
				buf = nil
				dropping = true
			default:
				buf = append(buf, chunk...)
			}
		}
		switch {
		case err == nil:
			if !dropping {
				line := strings.TrimRight(string(buf), "\r\n")
				if line != "" {
					fn([]byte(line))
				}
			}
			buf = nil
			dropping = false
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			if !dropping && len(buf) > 0 {
				fn([]byte(strings.TrimRight(string(buf), "\r\n")))
			}
			return nil
		default:
			return err
		}
	}
}
