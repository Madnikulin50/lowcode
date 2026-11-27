package vor

import (
	"regexp"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var rowPrefixRe = regexp.MustCompile(`^(p[0-9]{4,}):`)

// CanonicalRowID — порт row_identity.canonical_row_id: схлопывание повторных
// префиксов частей без угадывания идентичности между частями.
func CanonicalRowID(value string) string {
	match := rowPrefixRe.FindStringSubmatch(value)
	if match == nil {
		return value
	}
	prefix := match[1] + ":"
	for len(value) >= 2*len(prefix) && value[:2*len(prefix)] == prefix+prefix {
		value = value[len(prefix):]
	}
	return value
}

// SelectedRow — порт row_identity.selected_row: точное написание небезопасно,
// если идентичность повторяется у второй строки.
func SelectedRow(ids []string, row pyx.M, rows pyx.L) bool {
	canonical := CanonicalRowID(pyx.GetS(row, "id"))
	count := 0
	for _, r := range rows {
		rm, _ := r.(pyx.M)
		if rm != nil && CanonicalRowID(pyx.GetS(rm, "id")) == canonical {
			count++
		}
	}
	if count != 1 {
		return false
	}
	for _, id := range ids {
		if CanonicalRowID(id) == canonical {
			return true
		}
	}
	return false
}

var _ = canonjson.MustCanonical
