// Package canonjson воспроизводит каноническую JSON-сериализацию python-обработчика:
//
//	json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(',',':'), allow_nan=False)
//
// Байт-в-байт совместимость критична: manifestHash, квитанции чтения,
// requestHash и paid-migration опираются на sha256 канонической формы,
// а сохранённые ответы старой системы должны восприниматься без пересчёта.
package canonjson

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SanitizeStrings — рекурсивно удаляет NUL (\x00, запрещён в PostgreSQL jsonb:
// "unsupported Unicode escape sequence") и заменяет невалидный UTF-8 на U+FFFD
// во всех строках дерева map/slice. Текст САПР после pdftotext/OCR и ответы
// моделей могут содержать NUL перед записью в jsonb.
func SanitizeStrings(v any) any {
	switch t := v.(type) {
	case string:
		if !strings.Contains(t, "\x00") && utf8.ValidString(t) {
			return t
		}
		t = strings.ReplaceAll(t, "\x00", "")
		return strings.ToValidUTF8(t, "\uFFFD")
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[SanitizeStrings(k).(string)] = SanitizeStrings(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = SanitizeStrings(val)
		}
		return out
	default:
		return v
	}
}

// MarshalClean — json.Marshal после SanitizeStrings: безопасная запись в jsonb.
func MarshalClean(v any) ([]byte, error) {
	return json.Marshal(SanitizeStrings(v))
}

// ErrNaN — аналог python allow_nan=False.
var ErrNaN = errors.New("canonjson: NaN/Inf not allowed")

// RawNumber — точный JSON numeric literal, вставляется без перекодирования
// (порт exact_json: Decimal сериализуется как число, а не строка).
type RawNumber string

// Canonical сериализует value в каноническую форму python json.dumps.
func Canonical(value any) (string, error) {
	var buf bytes.Buffer
	if err := writeValue(&buf, value); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// MustCanonical — Canonical с паникой по ошибке; для тестов и эталонов.
func MustCanonical(value any) string {
	s, err := Canonical(value)
	if err != nil {
		panic(err)
	}
	return s
}

// Sha256 — sha256 hex канонической формы (порт rule_runtime.sha).
func Sha256(value any) (string, error) {
	s, err := Canonical(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:]), nil
}

// MustSha256 — Sha256 с паникой по ошибке.
func MustSha256(value any) string {
	d, err := Sha256(value)
	if err != nil {
		panic(err)
	}
	return d
}

// Sha256String — sha256 hex от готовой строки (порт hashlib.sha256(raw.encode())).
func Sha256String(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func writeValue(buf *bytes.Buffer, value any) error {
	switch v := value.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if v {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeString(buf, v)
	case int:
		buf.WriteString(strconv.Itoa(v))
	case int8:
		buf.WriteString(strconv.FormatInt(int64(v), 10))
	case int16:
		buf.WriteString(strconv.FormatInt(int64(v), 10))
	case int32:
		buf.WriteString(strconv.FormatInt(int64(v), 10))
	case int64:
		buf.WriteString(strconv.FormatInt(v, 10))
	case uint:
		buf.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint8:
		buf.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint16:
		buf.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint32:
		buf.WriteString(strconv.FormatUint(uint64(v), 10))
	case uint64:
		buf.WriteString(strconv.FormatUint(v, 10))
	case float32:
		return writeFloat(buf, float64(v), 32)
	case float64:
		return writeFloat(buf, v, 64)
	case json.Number:
		// Литерал уже в JSON-форме; эмитим как есть после валидации.
		if !validNumberLiteral(string(v)) {
			return fmt.Errorf("canonjson: invalid json.Number %q", string(v))
		}
		buf.WriteString(string(v))
	case RawNumber:
		if !validNumberLiteral(string(v)) {
			return fmt.Errorf("canonjson: invalid RawNumber %q", string(v))
		}
		buf.WriteString(string(v))
	case *big.Int:
		if v == nil {
			buf.WriteString("null")
		} else {
			buf.WriteString(v.Text(10))
		}
	case map[string]any:
		return writeObject(buf, v)
	case map[string]string:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, k)
			buf.WriteByte(':')
			if err := writeValue(buf, v[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeValue(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case []string:
		buf.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeString(buf, item)
		}
		buf.WriteByte(']')
	default:
		return fmt.Errorf("canonjson: unsupported type %T", value)
	}
	return nil
}

func writeObject(buf *bytes.Buffer, m map[string]any) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		writeString(buf, k)
		buf.WriteByte(':')
		if err := writeValue(buf, m[k]); err != nil {
			return err
		}
	}
	buf.WriteByte('}')
	return nil
}

// writeString — эквивалент python json.dumps(str, ensure_ascii=False):
// короткие экранировки \b \f \n \r \t, остальные управляющие <0x20 — \u00xx,
// не-ASCII и DEL (0x7f) — без изменений.
func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(buf, `\u%04x`, c)
			} else {
				buf.WriteByte(c)
			}
		}
	}
	buf.WriteByte('"')
}

// writeFloat — repr(float) CPython: shortest round-trip digits, фиксированная
// запись при -4 <= exp < 16, иначе научная с двузначным минимумом экспоненты.
func writeFloat(buf *bytes.Buffer, f float64, bitSize int) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return ErrNaN
	}
	if bitSize == 32 {
		f = float64(float32(f))
	}
	if f == 0 {
		if math.Signbit(f) {
			buf.WriteString("-0.0")
		} else {
			buf.WriteString("0.0")
		}
		return nil
	}
	// Shortest digits через 'e'-форму: "1.2345e+20", "2.5e-05", "1e+16".
	es := strconv.FormatFloat(f, 'e', -1, bitSize)
	neg := strings.HasPrefix(es, "-")
	if neg {
		es = es[1:]
	}
	mant, expStr, _ := strings.Cut(es, "e")
	exp, err := strconv.Atoi(expStr)
	if err != nil {
		return err
	}
	mant = strings.TrimSuffix(mant, ".0")
	digits := strings.Replace(mant, ".", "", 1)
	// digits — значащие цифры, exp — показатель первой цифры (value = 0.digits*10^(exp+1)).
	e := exp // value = d.ddd * 10^e
	var out string
	switch {
	case e >= 16 || e < -4:
		head := digits[:1]
		tail := digits[1:]
		if tail != "" {
			out = head + "." + tail
		} else {
			out = head
		}
		sign := "+"
		if e < 0 {
			sign = "-"
			e = -e
		}
		out = fmt.Sprintf("%se%s%02d", out, sign, e)
	case e >= 0:
		if e >= len(digits)-1 {
			out = digits + strings.Repeat("0", e-len(digits)+1) + ".0"
		} else {
			out = digits[:e+1] + "." + digits[e+1:]
		}
	default: // -4 <= e < 0
		out = "0." + strings.Repeat("0", -e-1) + digits
	}
	if neg {
		out = "-" + out
	}
	buf.WriteString(out)
	return nil
}

// validNumberLiteral — строгая проверка JSON-числа (-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?).
func validNumberLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' {
		i++
		if i == len(s) {
			return false
		}
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

// ParseCanonical разбирает канонический/любой JSON с сохранением чисел
// как json.Number (большие int не теряют точность — как в python).
func ParseCanonical(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}
