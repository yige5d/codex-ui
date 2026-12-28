package mcp

// 零依赖的 Codex config.toml 读写器。
//
// 只解析/改写 mcp_servers 相关的表与点分键，其余配置字节原样保留：
// config.toml 里还有 model_providers、plugins、skills 等 Codex 自己的配置，
// 整份重新序列化会把这些内容（以及注释、排版）改掉。这里先扫出属于
// mcp_servers 的语句/表区间，改写时只删这些区间、把新的 mcp_servers 块追加到
// 末尾；区间之外的原始字节一个都不动。
//
// 支持 strings / arrays / inline tables / bools / numbers / nested tables；
// 顶层内联 `mcp_servers = {...}` 拒绝并给出明确错误（改写它必须理解整份文档结构，
// 不做半吊子实现）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrUnsupportedInlineMCP 表示 config.toml 用顶层内联表写了 mcp_servers。
var ErrUnsupportedInlineMCP = errors.New("mcp: 不支持内联 mcp_servers = {...}，请改用 [mcp_servers.<name>] 表")

// 已知的 mcp_servers.<name> 字段（Codex 原生字段名）。
// 顺序也是写回时的字段顺序，保证 diff 稳定。
var mcpKnownFields = []string{
	"command",
	"args",
	"env",
	"env_vars",
	"cwd",
	"url",
	"bearer_token_env_var",
	"http_headers",
	"env_http_headers",
	"enabled",
	"enabled_tools",
	"disabled_tools",
	"startup_timeout_sec",
	"tool_timeout_sec",
	"oauth",
	"oauth_resource",
}

var mcpKnownFieldSet = func() map[string]bool {
	out := make(map[string]bool, len(mcpKnownFields)+1)
	for _, k := range mcpKnownFields {
		out[k] = true
	}
	// 旧 Claude JSON 的 type/transport 不写进 Codex TOML，但读到时认它。
	out["type"] = true
	out["transport"] = true
	return out
}()

// tomlRaw 保留无法归入 bool/int/float 的原子值原样（例如 TOML 日期时间）。
type tomlRaw string

type tomlSpan struct {
	start int
	end   int
}

type tomlMCPDoc struct {
	content []byte
	servers map[string]map[string]any
	spans   []tomlSpan
}

// parseTOMLMCP 解析 config.toml，取出 mcp_servers 下的通用 map，并记录需要删除的
// 原始区间（供写回时保留无关内容）。
func parseTOMLMCP(content []byte) (*tomlMCPDoc, error) {
	doc := &tomlMCPDoc{
		content: content,
		servers: map[string]map[string]any{},
	}
	rawServers := map[string]any{}
	var currentTable []string
	var activeSpan *tomlSpan
	var spans []tomlSpan

	flushActive := func() {
		if activeSpan != nil && activeSpan.end > activeSpan.start {
			spans = append(spans, *activeSpan)
		}
		activeSpan = nil
	}
	isMCPPath := func(path []string) bool {
		return len(path) > 0 && path[0] == "mcp_servers"
	}

	i := 0
	for i < len(content) {
		// 跳过空白与注释，直到下一个语句。
		for i < len(content) {
			switch content[i] {
			case ' ', '\t', '\r', '\n':
				i++
			case '#':
				i = skipTOMLComment(content, i)
			default:
				goto statement
			}
		}
		break
	statement:
		if i >= len(content) {
			break
		}
		stmtStart := tomlLineStart(content, i)
		if content[i] == '[' {
			isArray := false
			i++
			if i < len(content) && content[i] == '[' {
				isArray = true
				i++
			}
			path, ni, err := parseTOMLKeyPath(content, i)
			if err != nil {
				return nil, fmt.Errorf("mcp: config.toml 表头解析失败: %w", err)
			}
			i = ni
			for i < len(content) && (content[i] == ' ' || content[i] == '\t') {
				i++
			}
			if isArray {
				if i+1 >= len(content) || content[i] != ']' || content[i+1] != ']' {
					return nil, errors.New("mcp: config.toml 表头缺少 ]]")
				}
				i += 2
			} else {
				if i >= len(content) || content[i] != ']' {
					return nil, errors.New("mcp: config.toml 表头缺少 ]")
				}
				i++
			}
			end, err := finishTOMLStatement(content, i)
			if err != nil {
				return nil, err
			}
			if isMCPPath(path) {
				if isArray {
					return nil, fmt.Errorf("mcp: config.toml 不支持数组表 [%s]", strings.Join(path, "."))
				}
				flushActive()
				if err := ensureTOMLTable(rawServers, path[1:]); err != nil {
					return nil, fmt.Errorf("mcp: config.toml 表头 %q 冲突: %w", strings.Join(path, "."), err)
				}
				activeSpan = &tomlSpan{start: stmtStart, end: end}
			} else {
				flushActive()
			}
			currentTable = path
			i = end
			continue
		}

		keyPath, ni, err := parseTOMLKeyPath(content, i)
		if err != nil {
			return nil, fmt.Errorf("mcp: config.toml 键名解析失败: %w", err)
		}
		i = ni
		for i < len(content) && (content[i] == ' ' || content[i] == '\t') {
			i++
		}
		if i >= len(content) || content[i] != '=' {
			return nil, fmt.Errorf("mcp: config.toml 键 %q 缺少 =", strings.Join(keyPath, "."))
		}
		i++
		for i < len(content) && (content[i] == ' ' || content[i] == '\t') {
			i++
		}
		val, vi, err := parseTOMLValue(content, i)
		if err != nil {
			return nil, fmt.Errorf("mcp: config.toml 值解析失败（%s）: %w", strings.Join(keyPath, "."), err)
		}
		end, err := finishTOMLStatement(content, vi)
		if err != nil {
			return nil, err
		}
		fullPath := append(append([]string(nil), currentTable...), keyPath...)
		switch {
		case len(currentTable) == 0 && keyPath[0] == "mcp_servers":
			if len(keyPath) == 1 {
				return nil, ErrUnsupportedInlineMCP
			}
			if err := setTOMLNested(rawServers, keyPath[1:], val); err != nil {
				return nil, fmt.Errorf("mcp: config.toml %s 冲突: %w", strings.Join(keyPath, "."), err)
			}
			spans = append(spans, tomlSpan{start: stmtStart, end: end})
		case isMCPPath(currentTable):
			if len(fullPath) < 2 {
				return nil, ErrUnsupportedInlineMCP
			}
			if err := setTOMLNested(rawServers, fullPath[1:], val); err != nil {
				return nil, fmt.Errorf("mcp: config.toml %s 冲突: %w", strings.Join(fullPath, "."), err)
			}
			if activeSpan != nil {
				activeSpan.end = end
			}
		default:
			// 其余配置只跳过、不保留结构。
		}
		i = end
	}
	flushActive()

	for name, v := range rawServers {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("mcp: config.toml mcp_servers.%s 不是表", name)
		}
		doc.servers[name] = m
	}
	doc.spans = mergeSpans(spans)
	return doc, nil
}

func mergeSpans(spans []tomlSpan) []tomlSpan {
	if len(spans) < 2 {
		return spans
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	out := spans[:0]
	for _, sp := range spans {
		if sp.end <= sp.start {
			continue
		}
		if len(out) > 0 && sp.start <= out[len(out)-1].end {
			if sp.end > out[len(out)-1].end {
				out[len(out)-1].end = sp.end
			}
			continue
		}
		out = append(out, sp)
	}
	return out
}

func tomlLineStart(b []byte, i int) int {
	for i > 0 && b[i-1] != '\n' {
		i--
	}
	return i
}

func skipTOMLComment(b []byte, i int) int {
	for i < len(b) && b[i] != '\n' {
		i++
	}
	return i
}

func finishTOMLStatement(b []byte, i int) (int, error) {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	if i < len(b) && b[i] == '#' {
		i = skipTOMLComment(b, i)
	}
	if i >= len(b) {
		return len(b), nil
	}
	if b[i] == '\n' {
		return i + 1, nil
	}
	return 0, fmt.Errorf("语句末尾有多余字符 %q", string(b[i]))
}

func isTOMLBareKeyChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

// parseTOMLKeyPath 解析 bare / quoted 键，支持点分路径与点周围空白。
func parseTOMLKeyPath(b []byte, i int) ([]string, int, error) {
	var parts []string
	for {
		for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
			i++
		}
		if i >= len(b) {
			break
		}
		switch b[i] {
		case '"':
			s, ni, err := parseTOMLBasicString(b, i, false)
			if err != nil {
				return nil, i, err
			}
			parts = append(parts, s)
			i = ni
		case '\'':
			s, ni, err := parseTOMLLiteralString(b, i, false)
			if err != nil {
				return nil, i, err
			}
			parts = append(parts, s)
			i = ni
		default:
			start := i
			for i < len(b) && isTOMLBareKeyChar(b[i]) {
				i++
			}
			if i == start {
				if len(parts) == 0 {
					return nil, i, fmt.Errorf("缺少键名（位置 %d）", i)
				}
				return parts, i, nil
			}
			parts = append(parts, string(b[start:i]))
		}
		for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
			i++
		}
		if i < len(b) && b[i] == '.' {
			i++
			continue
		}
		break
	}
	if len(parts) == 0 {
		return nil, i, fmt.Errorf("缺少键名（位置 %d）", i)
	}
	return parts, i, nil
}

func parseTOMLValue(b []byte, i int) (any, int, error) {
	if i >= len(b) {
		return nil, i, errors.New("缺少值")
	}
	switch b[i] {
	case '"':
		triple := i+2 < len(b) && b[i+1] == '"' && b[i+2] == '"'
		return parseTOMLBasicString(b, i, triple)
	case '\'':
		triple := i+2 < len(b) && b[i+1] == '\'' && b[i+2] == '\''
		return parseTOMLLiteralString(b, i, triple)
	case '[':
		return parseTOMLArray(b, i)
	case '{':
		return parseTOMLInlineTable(b, i)
	default:
		return parseTOMLAtom(b, i)
	}
}

func parseTOMLAtom(b []byte, i int) (any, int, error) {
	start := i
	for i < len(b) {
		c := b[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == ']' || c == '}' || c == '#' {
			break
		}
		i++
	}
	if i == start {
		return nil, i, fmt.Errorf("无法识别的值（位置 %d）", start)
	}
	tok := string(b[start:i])
	switch tok {
	case "true":
		return true, i, nil
	case "false":
		return false, i, nil
	}
	if n, err := strconv.ParseInt(tok, 0, 64); err == nil {
		return n, i, nil
	}
	clean := strings.ReplaceAll(tok, "_", "")
	switch clean {
	case "inf", "+inf", "+Inf", "Inf":
		return math.Inf(1), i, nil
	case "-inf", "-Inf":
		return math.Inf(-1), i, nil
	case "nan", "+nan", "-nan", "NaN":
		return math.NaN(), i, nil
	}
	if f, err := strconv.ParseFloat(clean, 64); err == nil {
		return f, i, nil
	}
	return tomlRaw(tok), i, nil
}

func skipTOMLSpaceComments(b []byte, i int) int {
	for i < len(b) {
		c := b[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '#' {
			i = skipTOMLComment(b, i)
			continue
		}
		break
	}
	return i
}

func parseTOMLArray(b []byte, i int) (any, int, error) {
	i++ // [
	out := []any{}
	for {
		i = skipTOMLSpaceComments(b, i)
		if i >= len(b) {
			return nil, i, errors.New("数组没有闭合")
		}
		if b[i] == ']' {
			return out, i + 1, nil
		}
		val, ni, err := parseTOMLValue(b, i)
		if err != nil {
			return nil, ni, err
		}
		out = append(out, val)
		i = skipTOMLSpaceComments(b, ni)
		if i >= len(b) {
			return nil, i, errors.New("数组没有闭合")
		}
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] == ']' {
			return out, i + 1, nil
		}
		return nil, i, fmt.Errorf("数组元素之间缺少逗号（位置 %d）", i)
	}
}

func parseTOMLInlineTable(b []byte, i int) (any, int, error) {
	i++ // {
	out := map[string]any{}
	for {
		i = skipTOMLSpaceComments(b, i)
		if i >= len(b) {
			return nil, i, errors.New("内联表没有闭合")
		}
		if b[i] == '}' {
			return out, i + 1, nil
		}
		path, ni, err := parseTOMLKeyPath(b, i)
		if err != nil {
			return nil, ni, err
		}
		i = ni
		for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
			i++
		}
		if i >= len(b) || b[i] != '=' {
			return nil, i, errors.New("内联表键缺少 =")
		}
		i++
		for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
			i++
		}
		val, vi, err := parseTOMLValue(b, i)
		if err != nil {
			return nil, vi, err
		}
		if err := setTOMLNested(out, path, val); err != nil {
			return nil, vi, err
		}
		i = skipTOMLSpaceComments(b, vi)
		if i >= len(b) {
			return nil, i, errors.New("内联表没有闭合")
		}
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] == '}' {
			return out, i + 1, nil
		}
		return nil, i, fmt.Errorf("内联表元素之间缺少逗号（位置 %d）", i)
	}
}

// parseTOMLBasicString 解析 basic string（双引号，支持三引号）。
func parseTOMLBasicString(b []byte, i int, triple bool) (string, int, error) {
	var out strings.Builder
	if triple {
		if i+3 > len(b) || string(b[i:i+3]) != `"""` {
			return "", i, errors.New("多行字符串缺少开引号")
		}
		i += 3
		// 开头紧接的换行不算内容。
		if i < len(b) && b[i] == '\r' {
			i++
		}
		if i < len(b) && b[i] == '\n' {
			i++
		}
		for i < len(b) {
			if i+3 <= len(b) && string(b[i:i+3]) == `"""` {
				return out.String(), i + 3, nil
			}
			c := b[i]
			if c == '\\' {
				// 行尾反斜杠：吞掉换行与后续空白。
				j := i + 1
				for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r') {
					j++
				}
				if j < len(b) && b[j] == '\n' {
					j++
					for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
						j++
					}
					i = j
					continue
				}
				r, ni, err := decodeTOMLEscape(b, i)
				if err != nil {
					return "", i, err
				}
				out.WriteRune(r)
				i = ni
				continue
			}
			r, size := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && size == 1 {
				return "", i, errors.New("字符串包含非法 UTF-8")
			}
			out.WriteRune(r)
			i += size
		}
		return "", i, errors.New("多行字符串没有闭合")
	}
	if i >= len(b) || b[i] != '"' {
		return "", i, errors.New("字符串缺少开引号")
	}
	i++
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return out.String(), i + 1, nil
		}
		if c == '\n' || c == '\r' {
			return "", i, errors.New("单行字符串中出现换行")
		}
		if c == '\\' {
			r, ni, err := decodeTOMLEscape(b, i)
			if err != nil {
				return "", i, err
			}
			out.WriteRune(r)
			i = ni
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			return "", i, errors.New("字符串包含非法 UTF-8")
		}
		out.WriteRune(r)
		i += size
	}
	return "", i, errors.New("字符串没有闭合")
}

func decodeTOMLEscape(b []byte, i int) (rune, int, error) {
	if i+1 >= len(b) {
		return 0, i, errors.New("转义序列不完整")
	}
	switch b[i+1] {
	case 'b':
		return '\b', i + 2, nil
	case 't':
		return '\t', i + 2, nil
	case 'n':
		return '\n', i + 2, nil
	case 'f':
		return '\f', i + 2, nil
	case 'r':
		return '\r', i + 2, nil
	case '"':
		return '"', i + 2, nil
	case '\\':
		return '\\', i + 2, nil
	case 'u':
		if i+6 > len(b) {
			return 0, i, errors.New("\\u 转义不完整")
		}
		v, err := strconv.ParseUint(string(b[i+2:i+6]), 16, 32)
		if err != nil {
			return 0, i, fmt.Errorf("\\u 转义非法: %v", err)
		}
		return rune(v), i + 6, nil
	case 'U':
		if i+10 > len(b) {
			return 0, i, errors.New("\\U 转义不完整")
		}
		v, err := strconv.ParseUint(string(b[i+2:i+10]), 16, 32)
		if err != nil {
			return 0, i, fmt.Errorf("\\U 转义非法: %v", err)
		}
		return rune(v), i + 10, nil
	default:
		return 0, i, fmt.Errorf("未知转义 \\%c", b[i+1])
	}
}

func parseTOMLLiteralString(b []byte, i int, triple bool) (string, int, error) {
	if !triple {
		if i >= len(b) || b[i] != '\'' {
			return "", i, errors.New("字面字符串缺少开引号")
		}
		i++
		start := i
		for i < len(b) {
			if b[i] == '\'' {
				return string(b[start:i]), i + 1, nil
			}
			if b[i] == '\n' || b[i] == '\r' {
				return "", i, errors.New("单行字面字符串中出现换行")
			}
			i++
		}
		return "", i, errors.New("字面字符串没有闭合")
	}
	if i+3 > len(b) || string(b[i:i+3]) != `'''` {
		return "", i, errors.New("多行字面字符串缺少开引号")
	}
	i += 3
	if i < len(b) && b[i] == '\r' {
		i++
	}
	if i < len(b) && b[i] == '\n' {
		i++
	}
	start := i
	for i+3 <= len(b) {
		if string(b[i:i+3]) == `'''` {
			return string(b[start:i]), i + 3, nil
		}
		i++
	}
	return "", i, errors.New("多行字面字符串没有闭合")
}

func ensureTOMLTable(root map[string]any, path []string) error {
	cur := root
	for _, seg := range path {
		next, ok := cur[seg]
		if !ok {
			m := map[string]any{}
			cur[seg] = m
			cur = m
			continue
		}
		m, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("键 %q 已经是非表值", seg)
		}
		cur = m
	}
	return nil
}

func setTOMLNested(root map[string]any, path []string, val any) error {
	if len(path) == 0 {
		return errors.New("空键路径")
	}
	cur := root
	for _, seg := range path[:len(path)-1] {
		next, ok := cur[seg]
		if !ok {
			m := map[string]any{}
			cur[seg] = m
			cur = m
			continue
		}
		m, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("键 %q 已经是非表值", seg)
		}
		cur = m
	}
	cur[path[len(path)-1]] = val
	return nil
}

// ---- 值编码 ----

func tomlKey(s string) string {
	if s == "" {
		return `""`
	}
	for i := 0; i < len(s); i++ {
		if !isTOMLBareKeyChar(s[i]) {
			return quoteTOMLString(s)
		}
	}
	return s
}

func quoteTOMLString(s string) string {
	// JSON 字符串转义是 TOML basic string 的子集（\" \\ \b \f \n \r \t \uXXXX）。
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// FormatTOMLValue 把 Go 值编码成 TOML 值文本（供 shim 生成 `-c` 参数复用）。
func FormatTOMLValue(v any) string {
	switch x := v.(type) {
	case nil:
		return `""`
	case string:
		return quoteTOMLString(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case tomlRaw:
		return string(x)
	case []string:
		parts := make([]string, len(x))
		for i, s := range x {
			parts[i] = quoteTOMLString(s)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = FormatTOMLValue(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]string:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, tomlKey(k)+"="+quoteTOMLString(x[k]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, tomlKey(k)+"="+FormatTOMLValue(x[k]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	case *int:
		if x == nil {
			return `""`
		}
		return strconv.Itoa(*x)
	default:
		return quoteTOMLString(fmt.Sprint(v))
	}
}

// renderMCPBlock 把通用 mcp_servers map 渲染成标准 `[mcp_servers.<name>]` 表。
func renderMCPBlock(servers map[string]map[string]any) []byte {
	if len(servers) == 0 {
		return nil
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out bytes.Buffer
	for idx, name := range names {
		if idx > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("[mcp_servers.")
		out.WriteString(tomlKey(name))
		out.WriteString("]\n")
		entry := servers[name]
		seen := map[string]bool{}
		writeField := func(k string) {
			v, ok := entry[k]
			if !ok || v == nil || seen[k] {
				return
			}
			seen[k] = true
			out.WriteString(tomlKey(k))
			out.WriteString(" = ")
			out.WriteString(FormatTOMLValue(v))
			out.WriteByte('\n')
		}
		for _, k := range mcpKnownFields {
			writeField(k)
		}
		extras := make([]string, 0)
		for k := range entry {
			if !mcpKnownFieldSet[k] && entry[k] != nil {
				extras = append(extras, k)
			}
		}
		sort.Strings(extras)
		for _, k := range extras {
			writeField(k)
		}
	}
	return out.Bytes()
}

// spliceMCPBlock 从原配置里删掉所有 mcp_servers 区间，再追加新的 mcp_servers 块。
// 其余字节原样保留。
func spliceMCPBlock(original []byte, spans []tomlSpan, servers map[string]map[string]any) []byte {
	var leftover bytes.Buffer
	last := 0
	for _, sp := range spans {
		start, end := sp.start, sp.end
		if start < last {
			start = last
		}
		if start > len(original) {
			start = len(original)
		}
		if end > len(original) {
			end = len(original)
		}
		if start > last {
			leftover.Write(original[last:start])
		}
		if end > last {
			last = end
		}
	}
	if last < len(original) {
		leftover.Write(original[last:])
	}
	out := leftover.Bytes()
	block := renderMCPBlock(servers)
	if len(block) > 0 {
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, block...)
	}
	return out
}

// ---- Server <-> TOML map ----

func tomlStringOf(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func tomlStringSlice(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...), true
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func tomlStringMap(v any) (map[string]string, bool) {
	switch x := v.(type) {
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out, true
	case map[string]any:
		out := make(map[string]string, len(x))
		for k, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out[k] = s
		}
		return out, true
	default:
		return nil, false
	}
}

func tomlIntOf(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		if x < math.MinInt32 || x > math.MaxInt32 {
			return 0, false
		}
		return int(x), true
	case tomlRaw:
		n, err := strconv.ParseInt(strings.ReplaceAll(string(x), "_", ""), 10, 32)
		if err != nil {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

func tomlBoolOf(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// parseTOMLServer 把 mcp_servers.<name> 的通用 map 解析成 Server（含未知字段到 Extra）。
func parseTOMLServer(name, scope, path string, entry map[string]any) (Server, error) {
	s := Server{Name: name, Scope: scope, ConfigPath: path}
	bad := func(field string) error {
		return fmt.Errorf("mcp: %s mcp_servers.%s.%s 类型不对", path, name, field)
	}
	if v, ok := entry["type"]; ok {
		t, ok := tomlStringOf(v)
		if !ok {
			return Server{}, bad("type")
		}
		s.Type = strings.ToLower(strings.TrimSpace(t))
	}
	if v, ok := entry["transport"]; ok && s.Type == "" {
		t, ok := tomlStringOf(v)
		if !ok {
			return Server{}, bad("transport")
		}
		s.Type = strings.ToLower(strings.TrimSpace(t))
	}
	if s.Type == TypeSSE {
		s.Type = TypeHTTP
	}
	for _, spec := range []struct {
		key string
		dst *string
	}{
		{"command", &s.Command},
		{"url", &s.URL},
		{"cwd", &s.Cwd},
		{"bearer_token_env_var", &s.BearerTokenEnvVar},
		{"oauth_resource", &s.OAuthResource},
	} {
		if v, ok := entry[spec.key]; ok {
			str, ok := tomlStringOf(v)
			if !ok {
				return Server{}, bad(spec.key)
			}
			*spec.dst = str
		}
	}
	for _, spec := range []struct {
		key string
		dst *[]string
	}{
		{"args", &s.Args},
		{"env_vars", &s.EnvVars},
		{"enabled_tools", &s.EnabledTools},
		{"disabled_tools", &s.DisabledTools},
	} {
		if v, ok := entry[spec.key]; ok {
			list, ok := tomlStringSlice(v)
			if !ok {
				return Server{}, bad(spec.key)
			}
			*spec.dst = list
		}
	}
	for _, spec := range []struct {
		key string
		dst *map[string]string
	}{
		{"env", &s.Env},
		{"http_headers", &s.Headers},
		{"env_http_headers", &s.EnvHTTPHeaders},
	} {
		if v, ok := entry[spec.key]; ok {
			m, ok := tomlStringMap(v)
			if !ok {
				return Server{}, bad(spec.key)
			}
			*spec.dst = m
		}
	}
	if v, ok := entry["enabled"]; ok {
		b, ok := tomlBoolOf(v)
		if !ok {
			return Server{}, bad("enabled")
		}
		s.Disabled = !b
	}
	for _, spec := range []struct {
		key string
		dst **int
	}{
		{"startup_timeout_sec", &s.StartupTimeoutSec},
		{"tool_timeout_sec", &s.ToolTimeoutSec},
	} {
		if v, ok := entry[spec.key]; ok {
			n, ok := tomlIntOf(v)
			if !ok {
				return Server{}, bad(spec.key)
			}
			nn := n
			*spec.dst = &nn
		}
	}
	if v, ok := entry["oauth"]; ok {
		m, ok := v.(map[string]any)
		if !ok {
			return Server{}, bad("oauth")
		}
		oauth := &OAuthConfig{}
		for key, dst := range map[string]*string{
			"client_id":     &oauth.ClientID,
			"client_secret": &oauth.ClientSecret,
			"callback_url":  &oauth.CallbackURL,
		} {
			if raw, exists := m[key]; exists {
				str, ok := tomlStringOf(raw)
				if !ok {
					return Server{}, bad("oauth." + key)
				}
				*dst = str
			}
		}
		if oauth.ClientID != "" || oauth.ClientSecret != "" || oauth.CallbackURL != "" {
			s.OAuth = oauth
		}
	}
	if s.Type == "" {
		if s.URL != "" {
			s.Type = TypeHTTP
		} else {
			s.Type = TypeStdio
		}
	}
	// 未知字段保留下来：面板编辑一条服务时不丢别人手写的 tools / experimental 等配置。
	for k, v := range entry {
		if mcpKnownFieldSet[k] {
			continue
		}
		if s.Extra == nil {
			s.Extra = map[string]any{}
		}
		s.Extra[k] = cloneTOMLValue(v)
	}
	return s, nil
}

func cloneTOMLValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneTOMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneTOMLValue(val)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out
	case []string:
		return append([]string(nil), x...)
	default:
		return v
	}
}

// CodexFields 返回这条服务写入 Codex `mcp_servers.<name>` 的字段 map
// （字段名是 Codex 原生 TOML 名）。shim 用它构造 thread 级配置覆盖。
func (s Server) CodexFields() map[string]any {
	out := map[string]any{}
	entry := applyServerToMap(nil, s)
	for k, v := range entry {
		out[k] = v
	}
	return out
}

// applyServerToMap 把 Server 的已知字段合并进 entries（保留未知字段）。
// enabled 不写 true：Codex 默认启用，只有停用才写 enabled=false。
func applyServerToMap(existing map[string]any, s Server) map[string]any {
	out := map[string]any{}
	for k, v := range existing {
		out[k] = v
	}
	var existingOAuth map[string]any
	if m, ok := out["oauth"].(map[string]any); ok {
		existingOAuth = m
	}
	for _, k := range mcpKnownFields {
		delete(out, k)
	}
	delete(out, "type")
	delete(out, "transport")

	if s.Type == TypeHTTP {
		if s.URL != "" {
			out["url"] = s.URL
		}
		if len(s.Headers) > 0 {
			out["http_headers"] = cloneStringMap(s.Headers)
		}
	} else {
		if s.Command != "" {
			out["command"] = s.Command
		}
		if len(s.Args) > 0 {
			out["args"] = append([]string(nil), s.Args...)
		}
		if len(s.Env) > 0 {
			out["env"] = cloneStringMap(s.Env)
		}
	}
	// 高级字段不按传输类型裁剪：界面允许填写，且保留它们不会伤害另一种类型。
	if len(s.EnvVars) > 0 {
		out["env_vars"] = append([]string(nil), s.EnvVars...)
	}
	if s.Cwd != "" {
		out["cwd"] = s.Cwd
	}
	if s.BearerTokenEnvVar != "" {
		out["bearer_token_env_var"] = s.BearerTokenEnvVar
	}
	if len(s.EnvHTTPHeaders) > 0 {
		out["env_http_headers"] = cloneStringMap(s.EnvHTTPHeaders)
	}
	if s.OAuth != nil {
		om := map[string]any{}
		for k, v := range existingOAuth {
			om[k] = v
		}
		for _, key := range []string{"client_id", "client_secret", "callback_url"} {
			delete(om, key)
		}
		if s.OAuth.ClientID != "" {
			om["client_id"] = s.OAuth.ClientID
		}
		if s.OAuth.ClientSecret != "" {
			om["client_secret"] = s.OAuth.ClientSecret
		}
		if s.OAuth.CallbackURL != "" {
			om["callback_url"] = s.OAuth.CallbackURL
		}
		if len(om) > 0 {
			out["oauth"] = om
		}
	}
	if s.OAuthResource != "" {
		out["oauth_resource"] = s.OAuthResource
	}
	if len(s.EnabledTools) > 0 {
		out["enabled_tools"] = append([]string(nil), s.EnabledTools...)
	}
	if len(s.DisabledTools) > 0 {
		out["disabled_tools"] = append([]string(nil), s.DisabledTools...)
	}
	if s.StartupTimeoutSec != nil {
		out["startup_timeout_sec"] = int64(*s.StartupTimeoutSec)
	}
	if s.ToolTimeoutSec != nil {
		out["tool_timeout_sec"] = int64(*s.ToolTimeoutSec)
	}
	if s.Disabled {
		out["enabled"] = false
	}
	for k, v := range s.Extra {
		if mcpKnownFieldSet[k] {
			continue
		}
		if _, exists := out[k]; !exists {
			out[k] = cloneTOMLValue(v)
		}
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ReadProjectServers 读取 `<cwd>/.codex/config.toml` 里的 mcp_servers 表。
//
// 给 codex-shim 用：用户级配置由 Codex 自己从 $CODEX_HOME/config.toml 读取，
// 项目级配置在会话未信任时 Codex 可能不读，所以 shim 把它作为 thread 级覆盖注入。
// 读取前拒绝 .codex 或 config.toml 上的符号链接。
func ReadProjectServers(cwd string) (map[string]Server, error) {
	if strings.TrimSpace(cwd) == "" {
		return map[string]Server{}, nil
	}
	path := projectPath(cwd)
	doc, err := loadTOMLDoc(path, cwd)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Server, len(doc.servers))
	for name, entry := range doc.servers {
		srv, err := parseTOMLServer(name, ScopeProject, path, entry)
		if err != nil {
			return nil, err
		}
		out[name] = srv
	}
	return out, nil
}

// loadTOMLDoc 安全读取并解析一份 config.toml；文件不存在返回空文档。
func loadTOMLDoc(path, base string) (*tomlMCPDoc, error) {
	if err := ensureReadable(base, path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &tomlMCPDoc{servers: map[string]map[string]any{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mcp: 读取配置: %w", err)
	}
	if len(b) > maxConfig {
		return nil, fmt.Errorf("mcp: %s 超过 %d 字节，拒绝读取", path, maxConfig)
	}
	doc, err := parseTOMLMCP(b)
	if err != nil {
		return nil, fmt.Errorf("mcp: %s: %w", path, err)
	}
	return doc, nil
}
