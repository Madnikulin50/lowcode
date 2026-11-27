// Package pyx — мелкие хелперы для 1:1-портов python-модулей: доступ к
// map[string]any без паники, deep-copy через канонический JSON, ключи ссылок.
package pyx

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
)

// M — сокращение для dict.
type M = map[string]any

// L — сокращение для list.
type L = []any

// Get — m[key] с nil-safe (m может быть nil, как dict.get).
func Get(m M, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

// GetM — m[key] как map; не-map или отсутствие → nil.
func GetM(m M, key string) M {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

// GetL — m[key] как list.
func GetL(m M, key string) L {
	if v, ok := m[key].([]any); ok {
		return v
	}
	return nil
}

// GetS — m[key] как string; не-string → "".
func GetS(m M, key string) string {
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

// GetB — m[key] как bool.
func GetB(m M, key string) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return false
}

// Has — key in m.
func Has(m M, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

// DeepCopy — copy.deepcopy для JSON-данных (через канонический JSON,
// числа сохраняются как json.Number без потери точности).
func DeepCopy(v any) any {
	raw := []byte(canonjson.MustCanonical(v))
	out, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(err)
	}
	return out
}

// DeepCopyM — DeepCopy с приведением к map.
func DeepCopyM(v any) M {
	if v == nil {
		return nil
	}
	if m, ok := DeepCopy(v).(map[string]any); ok {
		return m
	}
	return nil
}

// DeepCopyL — DeepCopy с приведением к list.
func DeepCopyL(v any) L {
	if v == nil {
		return nil
	}
	if l, ok := DeepCopy(v).([]any); ok {
		return l
	}
	return nil
}

// Num — нормализация числа из JSON в int64 (python int в ключах).
func Num(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err == nil {
			return i
		}
		f, _ := n.Float64()
		return int64(f)
	case float64:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	}
	return 0
}

// Str — fmt.Sprint через нормализацию чисел (json.Number → десятичный литерал).
func Str(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case json.Number:
		return n.String()
	case string:
		return n
	default:
		return fmt.Sprint(v)
	}
}

// SortedStrings — sorted(set(...)) для строк.
func SortedStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// SortedKeys — sorted(dict.keys()).
func SortedKeys(m M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RefKey — ключ (fileId, page) для множеств страниц.
type RefKey struct {
	FileID string
	Page   int64
}

// RefKeys — {(r['fileId'], r['page']) for r in refs} с None-фильтрацией python:
// python None в кортеже допустим; здесь Page=0 для не-числа, FileID="" для nil.
func RefKeys(refs L) map[RefKey]bool {
	out := map[RefKey]bool{}
	for _, r := range refs {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		out[RefKey{FileID: Str(Get(m, "fileId")), Page: Num(Get(m, "page"))}] = true
	}
	return out
}

// Subset — a <= b для множеств ключей.
func Subset(a, b map[RefKey]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// SetFromStrings — set(list).
func SetFromStrings(in []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range in {
		out[s] = true
	}
	return out
}

// Pop — python dict.pop(key): удаляет и возвращает значение.
func Pop(m M, key string) any {
	v := m[key]
	delete(m, key)
	return v
}

// ToList — нормализация list-значений: []any проходит как есть, []string
// (нативные слайсы из Go-портов) конвертируется.
func ToList(v any) L {
	switch l := v.(type) {
	case nil:
		return nil
	case L:
		return l
	case []string:
		out := make(L, len(l))
		for i, s := range l {
			out[i] = s
		}
		return out
	case []M:
		out := make(L, len(l))
		for i, m := range l {
			out[i] = m
		}
		return out
	default:
		return nil
	}
}

// ToStrList — list → []string (элементы через Str).
func ToStrList(v any) []string {
	out := []string{}
	for _, item := range ToList(v) {
		out = append(out, Str(item))
	}
	return out
}

// ToListM — list of map (аналог ToList с приведением элементов).
func ToListM(v any) []M {
	out := []M{}
	for _, item := range ToList(v) {
		if m, ok := item.(M); ok {
			out = append(out, m)
		}
	}
	return out
}

// IsNumber — значение числовое (int/int64/float64/json.Number).
func IsNumber(v any) bool {
	switch v.(type) {
	case json.Number, int, int64, float64, int32:
		return true
	}
	return false
}
