// Package contracts — порт worker/agent_contracts.py и rule_runtime.RuleBlock:
// точное десятичное представление чисел на границе модели.
package contracts

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/shopspring/decimal"
)

// RuleBlock — программная блокировка с кодом (порт rule_runtime.RuleBlock).
type RuleBlock struct{ Code string }

func (e *RuleBlock) Error() string { return e.Code }

// NewBlock — конструктор с кодом.
func NewBlock(code string) *RuleBlock { return &RuleBlock{Code: code} }

// isFinite — shopspring decimal не имеет Inf/NaN, но входная строка могла
// их содержать (python Decimal('inf') проходит Decimal(str(value))).
func isFiniteString(s string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "+"), "-"))) {
	case "inf", "infinity", "nan":
		return false
	}
	return true
}

// Numeric — порт agent_contracts.numeric(value): точный decimal-литерал
// без бинарного float-шага. Ограничения: ≤100 значащих цифр, |экспонентa| ≤ 100.
// nil → "" (python возвращает None; на месте вызова решают).
func Numeric(value any) (string, error) {
	if value == nil {
		return "", nil
	}
	s, ok := value.(string)
	if !ok {
		s = fmt.Sprint(value)
	}
	if !isFiniteString(s) {
		return "", &RuleBlock{Code: "invalid_numeric_input"}
	}
	n, err := decimal.NewFromString(s)
	if err != nil {
		return "", &RuleBlock{Code: "invalid_numeric_input"}
	}
	digits := len(n.Coefficient().Text(10))
	if n.IsNegative() {
		digits-- // знак не является значащей цифрой
	}
	if digits > 100 || n.Exponent() > 100 || n.Exponent() < -100 {
		return "", &RuleBlock{Code: "executor_number_size_limit"}
	}
	// format(n,'f') — без экспоненты; хвостовые нули после точки срезаем.
	f := n.String()
	if strings.Contains(f, ".") {
		f = strings.TrimRight(strings.TrimRight(f, "0"), ".")
	}
	if n.IsZero() {
		return "0", nil
	}
	return f, nil
}

// MustNumeric — Numeric с паникой по ошибке (для тестов).
func MustNumeric(value any) string {
	s, err := Numeric(value)
	if err != nil {
		panic(err)
	}
	return s
}

// Number — порт rule_runtime.number(value): строгий Decimal из значения;
// bool/None → missing_numeric_input.
func Number(value any) (decimal.Decimal, error) {
	switch v := value.(type) {
	case nil:
		return decimal.Zero, &RuleBlock{Code: "missing_numeric_input"}
	case bool:
		return decimal.Zero, &RuleBlock{Code: "missing_numeric_input"}
	case decimal.Decimal:
		return v, nil
	case string:
		if !isFiniteString(v) {
			return decimal.Zero, &RuleBlock{Code: "invalid_numeric_input"}
		}
		n, err := decimal.NewFromString(v)
		if err != nil {
			return decimal.Zero, &RuleBlock{Code: "invalid_numeric_input"}
		}
		return n, nil
	case int, int8, int16, int32, int64:
		return decimal.NewFromInt(anyInt64(value)), nil
	case float64:
		if v != v || v > 1e100 || v < -1e100 {
			return decimal.Zero, &RuleBlock{Code: "invalid_numeric_input"}
		}
		return decimal.NewFromFloat(v), nil
	default:
		s := fmt.Sprint(value)
		if !isFiniteString(s) {
			return decimal.Zero, &RuleBlock{Code: "invalid_numeric_input"}
		}
		n, err := decimal.NewFromString(s)
		if err != nil {
			return decimal.Zero, &RuleBlock{Code: "invalid_numeric_input"}
		}
		return n, nil
	}
}

func anyInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int8:
		return int64(n)
	case int16:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	}
	return 0
}

// DecimalDigits — число значащих цифр (для лимитов размера числа).
func DecimalDigits(n decimal.Decimal) int {
	d := len(new(big.Int).Abs(n.Coefficient()).Text(10))
	return d
}
