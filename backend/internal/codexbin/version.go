package codexbin

import (
	"regexp"
	"strconv"
	"strings"
)

var versionRE = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

func validVersion(v string) bool { return versionRE.MatchString(v) }

// Compare 按语义化版本比较 a 与 b：a 新返回 1，相同返回 0，a 旧返回 -1。
func Compare(a, b string) int {
	am := parseVersion(a)
	bm := parseVersion(b)
	for i := range 3 {
		if am[i] != bm[i] {
			if am[i] > bm[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func parseVersion(v string) [3]int {
	var core [3]int
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return core
	}
	for i := range 3 {
		core[i], _ = strconv.Atoi(m[i+1])
	}
	return core
}

func removeString(list []string, want string) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v != want {
			out = append(out, v)
		}
	}
	return out
}

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}
