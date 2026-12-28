package threadimport

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"codexui/backend/internal/codex"
)

// Converted 是一次 Codex Thread → claude 格式转录的转换结果。
type Converted struct {
	// Rows 与 Bytes 是同一批行：Rows 给测试/调用方检查，Bytes 是待落盘的 jsonl。
	Rows           []map[string]any
	Bytes          []byte
	CreatedAt      time.Time
	LastMessageAt  time.Time
	HasUserMessage bool
}

// ConvertThread 把一条 Thread 的轮次与条目转换成 claude 格式的转录行。
//
// 转换只依赖协议返回的数据；历史来源不解析 rollout 文件（rollout 只用于
// ReadRolloutMeta 读取权限元数据，见 rollout.go）。
func ConvertThread(thread codex.ThreadSummary, turns []codex.ThreadTurn, items []codex.ThreadItemEntry) (Converted, error) {
	c := &converter{
		thread:    thread,
		sessionID: strings.TrimSpace(thread.SessionID),
		cwd:       strings.TrimSpace(thread.Cwd),
		model:     strings.TrimSpace(thread.Model),
		turnStart: make(map[string]time.Time, len(turns)),
	}
	if c.sessionID == "" {
		c.sessionID = strings.TrimSpace(thread.ID)
	}
	if c.model == "" {
		c.model = "codex"
	}
	if thread.CreatedAt > 0 {
		c.threadCreated = time.Unix(thread.CreatedAt, 0).UTC()
	}
	for _, t := range turns {
		if t.StartedAt != nil && *t.StartedAt > 0 {
			c.turnStart[t.ID] = time.Unix(*t.StartedAt, 0).UTC()
		}
	}
	var out Converted
	for _, entry := range items {
		rows, userAt, err := c.convertItem(entry)
		if err != nil {
			// 单条坏 JSON 不能让整条 Thread 导入失败；落一条可读占位。
			rows = []map[string]any{c.systemRow(entry, "codex_item", "[这条 Codex 条目无法解析]")}
		}
		for _, row := range rows {
			ts := parseRowTime(row)
			if ts.IsZero() {
				ts = c.fallbackTime(entry)
			}
			if out.CreatedAt.IsZero() || ts.Before(out.CreatedAt) {
				out.CreatedAt = ts
			}
			if !userAt.IsZero() {
				out.HasUserMessage = true
				if userAt.After(out.LastMessageAt) {
					out.LastMessageAt = userAt
				}
			}
			out.Rows = append(out.Rows, row)
		}
	}
	if !c.threadCreated.IsZero() && (out.CreatedAt.IsZero() || c.threadCreated.Before(out.CreatedAt)) {
		out.CreatedAt = c.threadCreated
	}
	if len(out.Rows) == 0 {
		return out, nil
	}
	var buf strings.Builder
	for _, row := range out.Rows {
		b, err := json.Marshal(row)
		if err != nil {
			return out, fmt.Errorf("threadimport: 序列化转录行: %w", err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	out.Bytes = []byte(buf.String())
	return out, nil
}

type converter struct {
	thread        codex.ThreadSummary
	sessionID     string
	cwd           string
	model         string
	threadCreated time.Time
	turnStart     map[string]time.Time
	lastTime      time.Time
}

func (c *converter) convertItem(entry codex.ThreadItemEntry) ([]map[string]any, time.Time, error) {
	var item map[string]any
	if err := json.Unmarshal(entry.Item, &item); err != nil {
		return nil, time.Time{}, err
	}
	typ := strings.TrimSpace(str(item["type"]))
	id := strings.TrimSpace(str(item["id"]))
	if id == "" {
		id = "item"
	}
	start, end := c.itemTimes(entry, item)
	rowTime := start
	if rowTime.IsZero() {
		rowTime = end
	}
	if rowTime.IsZero() {
		rowTime = c.fallbackTime(entry)
	}
	c.lastTime = rowTime
	ts := rowTime.Format(time.RFC3339Nano)
	turnID := strings.TrimSpace(entry.TurnID)

	switch typ {
	case "userMessage":
		blocks := userContentBlocks(item["content"], c.cwd)
		if len(blocks) == 0 {
			return nil, time.Time{}, nil
		}
		row := c.userRow(id, ts, turnID, blocks)
		return []map[string]any{row}, rowTime, nil
	case "agentMessage":
		text := str(item["text"])
		if text == "" {
			return nil, time.Time{}, nil
		}
		return []map[string]any{c.assistantRow(ts, turnID, id, []any{
			map[string]any{"type": "text", "text": text},
		})}, time.Time{}, nil
	case "reasoning":
		parts := stringList(item["summary"])
		if len(parts) == 0 {
			parts = stringList(item["content"])
		}
		if len(parts) == 0 {
			return nil, time.Time{}, nil
		}
		return []map[string]any{c.assistantRow(ts, turnID, id, []any{
			map[string]any{"type": "thinking", "thinking": strings.Join(parts, "\n\n")},
		})}, time.Time{}, nil
	case "plan":
		text := str(item["text"])
		if strings.TrimSpace(text) == "" {
			return nil, time.Time{}, nil
		}
		return []map[string]any{c.assistantRow(ts, turnID, id, []any{
			map[string]any{"type": "text", "text": text},
		})}, time.Time{}, nil
	case "commandExecution":
		cmd := str(item["command"])
		use := map[string]any{
			"type": "tool_use", "id": id, "name": "Bash",
			"input": map[string]any{"command": cmd},
		}
		status := str(item["status"])
		output := str(item["aggregatedOutput"])
		if output == "" {
			output = "(无输出)"
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		rows = append(rows, c.toolResultRow(ts, turnID, id, output, status != "completed", nil))
		return rows, time.Time{}, nil
	case "fileChange":
		var changes []fileChangeItem
		if raw, err := json.Marshal(item["changes"]); err == nil {
			_ = json.Unmarshal(raw, &changes)
		}
		if len(changes) == 0 {
			return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "[文件改动条目没有可显示的内容]")}, time.Time{}, nil
		}
		blocks := make([]any, 0, len(changes))
		for i, ch := range changes {
			blocks = append(blocks, fileChangeBlock(id, i, ch))
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, blocks)}
		status := str(item["status"])
		for i, ch := range changes {
			toolID := fmt.Sprintf("%s:%d", id, i)
			structured := map[string]any{
				"filePath":        ch.Path,
				"structuredPatch": parseUnifiedPatch(ch.Diff),
			}
			rows = append(rows, c.toolResultRow(ts, turnID, toolID, ch.Diff,
				status == "failed" || status == "declined", structured))
		}
		return rows, time.Time{}, nil
	case "mcpToolCall":
		server, tool := str(item["server"]), str(item["tool"])
		input := item["arguments"]
		if input == nil {
			input = map[string]any{}
		}
		use := map[string]any{
			"type": "tool_use", "id": id, "name": "mcp__" + server + "__" + tool, "input": input,
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		status := str(item["status"])
		out, isErr := mcpResultText(item)
		rows = append(rows, c.toolResultRow(ts, turnID, id, out, isErr || status != "completed", nil))
		return rows, time.Time{}, nil
	case "dynamicToolCall":
		tool := str(item["tool"])
		if tool == "" {
			tool = "dynamicToolCall"
		}
		input := item["arguments"]
		if input == nil {
			input = map[string]any{}
		}
		use := map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		out := "(无输出)"
		if v, ok := item["contentItems"]; ok && v != nil {
			if b, err := json.Marshal(v); err == nil {
				out = string(b)
			}
		} else if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		failed := item["success"] == false || str(item["status"]) == "failed"
		rows = append(rows, c.toolResultRow(ts, turnID, id, out, failed, nil))
		return rows, time.Time{}, nil
	case "collabAgentToolCall":
		tool := str(item["tool"])
		if tool == "" {
			tool = "collabAgentToolCall"
		}
		input := map[string]any{}
		if prompt := str(item["prompt"]); prompt != "" {
			input["prompt"] = prompt
		}
		for _, k := range []string{"model", "receiverThreadIds"} {
			if v, ok := item[k]; ok && v != nil {
				input[k] = v
			}
		}
		use := map[string]any{
			"type": "tool_use", "id": id, "name": "collab:" + tool, "input": input,
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		out := "(无输出)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		status := str(item["status"])
		rows = append(rows, c.toolResultRow(ts, turnID, id, out,
			status == "failed" || status == "interrupted", nil))
		return rows, time.Time{}, nil
	case "webSearch":
		query := str(item["query"])
		use := map[string]any{
			"type": "tool_use", "id": id, "name": "WebSearch",
			"input": map[string]any{"query": query},
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		out := "(无结果)"
		if v, ok := item["results"]; ok && v != nil {
			if b, err := json.Marshal(v); err == nil {
				out = string(b)
			}
		} else if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		rows = append(rows, c.toolResultRow(ts, turnID, id, out, false, nil))
		return rows, time.Time{}, nil
	case "imageGeneration":
		input := map[string]any{"prompt": str(item["revisedPrompt"])}
		if saved := str(item["savedPath"]); saved != "" {
			input["output_path"] = saved
		}
		use := map[string]any{
			"type": "tool_use", "id": id, "name": "ImageGeneration", "input": input,
		}
		rows := []map[string]any{c.assistantRow(ts, turnID, id, []any{use})}
		out := "(无输出)"
		if b, err := json.Marshal(item); err == nil {
			out = string(b)
		}
		rows = append(rows, c.toolResultRow(ts, turnID, id, out, item["failure"] != nil, nil))
		return rows, time.Time{}, nil
	case "contextCompaction":
		return []map[string]any{c.systemRowAt(ts, turnID, id, "compact_boundary", "上下文已压缩")}, time.Time{}, nil
	case "imageView":
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "[查看图片: "+str(item["path"])+"]")}, time.Time{}, nil
	case "hookPrompt":
		text := jsonText(item["fragments"], 4000)
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "Hook prompt: "+text)}, time.Time{}, nil
	case "subAgentActivity":
		text := fmt.Sprintf("[子代理活动: %s] %s", str(item["kind"]), str(item["agentPath"]))
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", text)}, time.Time{}, nil
	case "sleep":
		ms := int64Value(item["durationMs"])
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", fmt.Sprintf("[等待 %d ms]", ms))}, time.Time{}, nil
	case "enteredReviewMode":
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "进入审查模式："+str(item["review"]))}, time.Time{}, nil
	case "exitedReviewMode":
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "退出审查模式："+str(item["review"]))}, time.Time{}, nil
	case "functionCallOutput":
		name := str(item["name"])
		if name == "" {
			name = "tool"
		}
		out := contentText(item["output"])
		if out == "" {
			out = "(无输出)"
		}
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "工具输出（"+name+"）："+out)}, time.Time{}, nil
	case "":
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item", "[未识别的 Codex 条目] "+jsonText(item, 2000))}, time.Time{}, nil
	default:
		return []map[string]any{c.systemRowAt(ts, turnID, id, "codex_item",
			"[未识别的 Codex 条目: "+typ+"] "+jsonText(item, 2000))}, time.Time{}, nil
	}
}

// mcpResultText 把 MCP 调用的结果/错误折成 tool_result 的文本。
func mcpResultText(item map[string]any) (string, bool) {
	if errVal, ok := item["error"]; ok && errVal != nil {
		if m, ok := errVal.(map[string]any); ok {
			if msg := str(m["message"]); msg != "" {
				return msg, true
			}
		}
		return jsonText(errVal, 4000), true
	}
	if result, ok := item["result"]; ok && result != nil {
		return jsonText(result, 8000), false
	}
	return "(无输出)", false
}

type fileChangeItem struct {
	Path string `json:"path"`
	Kind struct {
		Type string `json:"type"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

func fileChangeBlock(itemID string, index int, ch fileChangeItem) map[string]any {
	added, removed := diffSides(ch.Diff)
	toolID := fmt.Sprintf("%s:%d", itemID, index)
	if ch.Kind.Type == "add" {
		return map[string]any{
			"type": "tool_use", "id": toolID, "name": "Write",
			"input": map[string]any{"file_path": ch.Path, "content": strings.Join(added, "\n")},
		}
	}
	return map[string]any{
		"type": "tool_use", "id": toolID, "name": "Edit",
		"input": map[string]any{
			"file_path": ch.Path, "old_string": strings.Join(removed, "\n"), "new_string": strings.Join(added, "\n"),
		},
	}
}

// ---- 行构造 ----

func (c *converter) userRow(itemID, ts, turnID string, blocks []any) map[string]any {
	row := map[string]any{
		"type":               "user",
		"uuid":               newUUID(),
		"sessionId":          c.sessionID,
		"cwd":                c.cwd,
		"timestamp":          ts,
		"message":            map[string]any{"role": "user", "content": blocks},
		"parent_tool_use_id": nil,
	}
	if turnID != "" {
		row["codex_turn_id"] = turnID
	}
	return row
}

func (c *converter) assistantRow(ts, turnID, itemID string, blocks []any) map[string]any {
	row := map[string]any{
		"type":      "assistant",
		"uuid":      newUUID(),
		"sessionId": c.sessionID,
		"cwd":       c.cwd,
		"timestamp": ts,
		"message": map[string]any{
			"id":      "msg_" + itemID,
			"type":    "message",
			"role":    "assistant",
			"model":   c.model,
			"content": blocks,
		},
		"parent_tool_use_id": nil,
	}
	if turnID != "" {
		row["codex_turn_id"] = turnID
	}
	return row
}

func (c *converter) toolResultRow(ts, turnID, toolUseID, content string, isError bool, structured any) map[string]any {
	block := map[string]any{
		"type":        "tool_result",
		"tool_use_id": toolUseID,
		"content":     content,
		"is_error":    isError,
	}
	row := map[string]any{
		"type":               "user",
		"uuid":               newUUID(),
		"sessionId":          c.sessionID,
		"cwd":                c.cwd,
		"timestamp":          ts,
		"message":            map[string]any{"role": "user", "content": []any{block}},
		"parent_tool_use_id": nil,
	}
	if structured != nil {
		row["tool_use_result"] = structured
	}
	if turnID != "" {
		row["codex_turn_id"] = turnID
	}
	return row
}

func (c *converter) systemRow(entry codex.ThreadItemEntry, subtype, content string) map[string]any {
	ts := c.fallbackTime(entry).Format(time.RFC3339Nano)
	return c.systemRowAt(ts, entry.TurnID, "", subtype, content)
}

func (c *converter) systemRowAt(ts, turnID, itemID, subtype, content string) map[string]any {
	row := map[string]any{
		"type":      "system",
		"subtype":   subtype,
		"content":   content,
		"uuid":      newUUID(),
		"sessionId": c.sessionID,
		"cwd":       c.cwd,
		"timestamp": ts,
	}
	if turnID != "" {
		row["codex_turn_id"] = turnID
	}
	_ = itemID
	return row
}

// ---- 时间 ----

func (c *converter) itemTimes(entry codex.ThreadItemEntry, item map[string]any) (time.Time, time.Time) {
	startMs := msValue(entry.StartedAtMs)
	if startMs == 0 {
		startMs = int64Value(item["startedAtMs"])
	}
	endMs := msValue(entry.CompletedAtMs)
	if endMs == 0 {
		endMs = int64Value(item["completedAtMs"])
	}
	if startMs == 0 {
		startMs = endMs
	}
	if endMs == 0 {
		endMs = startMs
	}
	fallback := c.fallbackTime(entry)
	start := msTime(startMs, fallback)
	end := msTime(endMs, start)
	return start, end
}

func (c *converter) fallbackTime(entry codex.ThreadItemEntry) time.Time {
	if t, ok := c.turnStart[strings.TrimSpace(entry.TurnID)]; ok && !t.IsZero() {
		return t
	}
	if !c.threadCreated.IsZero() {
		return c.threadCreated
	}
	if !c.lastTime.IsZero() {
		return c.lastTime
	}
	return time.Unix(0, 0).UTC()
}

func msValue(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func msTime(ms int64, fallback time.Time) time.Time {
	if ms <= 0 {
		return fallback
	}
	return time.Unix(0, ms*int64(time.Millisecond)).UTC()
}

func parseRowTime(row map[string]any) time.Time {
	s := str(row["timestamp"])
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// ---- 用户内容 ----

func userContentBlocks(raw any, cwd string) []any {
	items, ok := raw.([]any)
	if !ok {
		if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
			return []any{map[string]any{"type": "text", "text": s}}
		}
		return nil
	}
	out := make([]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		typ := str(m["type"])
		switch typ {
		case "text":
			if text, ok := m["text"].(string); ok {
				out = append(out, map[string]any{"type": "text", "text": text})
			}
		case "localImage":
			rawPath := str(m["path"])
			path := rawPath
			if path != "" && !filepath.IsAbs(path) && cwd != "" {
				path = filepath.Join(cwd, path)
			}
			if block, ok := localImageBlock(path); ok {
				out = append(out, block)
			} else if rawPath != "" {
				out = append(out, map[string]any{"type": "text", "text": "[image: " + rawPath + "]"})
			}
		case "image":
			ref := str(m["url"])
			if ref == "" {
				ref = str(m["fileId"])
			}
			if ref == "" {
				ref = "unknown"
			}
			out = append(out, map[string]any{"type": "text", "text": "[image: " + ref + "]"})
		case "audio", "localAudio":
			ref := str(m["url"])
			if ref == "" {
				ref = str(m["path"])
			}
			if ref == "" {
				ref = "unknown"
			}
			out = append(out, map[string]any{"type": "text", "text": "[audio: " + ref + "]"})
		case "skill":
			name := str(m["name"])
			if name == "" {
				name = str(m["path"])
			}
			out = append(out, map[string]any{"type": "text", "text": "[skill: " + name + "]"})
		case "mention":
			name := str(m["name"])
			if name == "" {
				name = str(m["path"])
			}
			out = append(out, map[string]any{"type": "text", "text": "@" + name})
		default:
			if typ == "" {
				typ = "unknown"
			}
			out = append(out, map[string]any{"type": "text", "text": "[unsupported user input: " + typ + "]"})
		}
	}
	return out
}

func localImageBlock(path string) (map[string]any, bool) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return nil, false
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() <= 0 || fi.Size() > 8<<20 {
		return nil, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	mediaType := strings.TrimSpace(strings.SplitN(http.DetectContentType(b), ";", 2)[0])
	if !strings.HasPrefix(mediaType, "image/") {
		return nil, false
	}
	return map[string]any{
		"type": "image",
		"source": map[string]any{
			"type": "base64", "media_type": mediaType, "data": base64.StdEncoding.EncodeToString(b),
		},
	}, true
}

// ---- 小工具 ----

func str(v any) string {
	s, _ := v.(string)
	return s
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func int64Value(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, _ := x.Int64()
		return n
	}
	return 0
}

func jsonText(v any, limit int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	s := string(b)
	if len(s) > limit {
		s = truncateUTF8(s, limit) + "…"
	}
	return s
}

func contentText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return jsonText(x, 4000)
	}
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

func diffSides(diff string) (added, removed []string) {
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			added = append(added, line[1:])
		case strings.HasPrefix(line, "-"):
			removed = append(removed, line[1:])
		}
	}
	return added, removed
}

// parseUnifiedPatch 把 unified diff 折成前端 structuredPatch 用的 hunk 数组。
// 与 codexshim 的同名函数保持同一形状（后者是实时路径，这里是导入路径）。
func parseUnifiedPatch(diff string) []map[string]any {
	var hunks []map[string]any
	var cur map[string]any
	var hlines []string
	flush := func() {
		if cur == nil {
			return
		}
		cur["lines"] = hlines
		hunks = append(hunks, cur)
		cur = nil
		hlines = nil
	}
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "@@") {
			flush()
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			os_, ol := parseHunkRange(fields[1], '-')
			ns, nl := parseHunkRange(fields[2], '+')
			cur = map[string]any{"oldStart": os_, "oldLines": ol, "newStart": ns, "newLines": nl}
			continue
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, "\\ No newline") || strings.HasPrefix(line, "diff ") ||
			strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if line == "" {
			hlines = append(hlines, " ")
		} else if line[0] == '+' || line[0] == '-' || line[0] == ' ' {
			hlines = append(hlines, line)
		}
	}
	flush()
	return hunks
}

func parseHunkRange(field string, sign byte) (int, int) {
	field = strings.TrimPrefix(field, string(sign))
	start, count := field, "1"
	if i := strings.IndexByte(field, ','); i >= 0 {
		start, count = field[:i], field[i+1:]
	}
	s, _ := parseInt(start)
	n, _ := parseInt(count)
	return s, n
}

func parseInt(s string) (int, bool) {
	n := 0
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(b[0:4]), hex.EncodeToString(b[4:6]),
		hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]),
		hex.EncodeToString(b[10:16]))
}
