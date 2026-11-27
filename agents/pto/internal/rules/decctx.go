// Package rules — порт rule_runtime.py: Decimal-контекст, формулы,
// реестр методологии (rules.json + overlay + versions), проверки строк ВОР.
package rules

import (
	"math/big"

	"github.com/shopspring/decimal"
)

// Ctx — эмуляция decimal.Context CPython: округление каждой операции
// до prec значащих цифр по ROUND_HALF_EVEN.
type Ctx struct {
	prec int
}

// NewCtx — контекст с точностью (28 — дефолт CPython).
func NewCtx(prec int) *Ctx { return &Ctx{prec: prec} }

// RoundSig — округление до prec значащих цифр ROUND_HALF_EVEN.
func RoundSig(d decimal.Decimal, prec int) decimal.Decimal {
	if d.IsZero() {
		return d
	}
	neg := d.IsNegative()
	coeff := new(big.Int).Abs(d.Coefficient())
	digits := len(coeff.Text(10))
	if digits <= prec {
		return d
	}
	drop := int64(digits - prec)
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(drop), nil)
	q, r := new(big.Int).QuoRem(coeff, pow, new(big.Int))
	half := new(big.Int).Quo(new(big.Int).Mul(pow, big.NewInt(1)), big.NewInt(2))
	cmp := r.Cmp(half)
	if cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
		q.Add(q, big.NewInt(1))
	}
	if neg {
		q.Neg(q)
	}
	return decimal.NewFromBigInt(q, d.Exponent()+int32(drop))
}

func (c *Ctx) round(d decimal.Decimal) decimal.Decimal { return RoundSig(d, c.prec) }

// Add — контекстное сложение.
func (c *Ctx) Add(a, b decimal.Decimal) decimal.Decimal { return c.round(a.Add(b)) }

// Sub — контекстное вычитание.
func (c *Ctx) Sub(a, b decimal.Decimal) decimal.Decimal { return c.round(a.Sub(b)) }

// Mul — контекстное умножение.
func (c *Ctx) Mul(a, b decimal.Decimal) decimal.Decimal { return c.round(a.Mul(b)) }

// Div — контекстное деление: точное частное, округленное до prec значащих
// цифр HALF_EVEN (как decimal.Context CPython; shopspring Div не подходит).
func (c *Ctx) Div(a, b decimal.Decimal) decimal.Decimal {
	if b.IsZero() {
		return decimal.Zero
	}
	sign := 1
	num := new(big.Int).Abs(a.Coefficient())
	den := new(big.Int).Abs(b.Coefficient())
	if a.IsNegative() {
		sign = -sign
	}
	if b.IsNegative() {
		sign = -sign
	}
	// a/b = (num/den) * 10^(ea-eb)
	shift := int64(a.Exponent()) - int64(b.Exponent())
	dn := int64(len(num.Text(10)))
	dd := int64(len(den.Text(10)))
	e := dn - dd // позиция первой значащей цифры приближённо
	// m = round_half_even(num * 10^(prec-1-e+shift) / den), экспонент = e-prec+1-shift
	k := int64(c.prec) - 1 - e + shift
	scaled := new(big.Int).Set(num)
	if k >= 0 {
		scaled.Mul(scaled, pow10(k))
	} else {
		den = new(big.Int).Mul(den, pow10(-k))
	}
	q, r := new(big.Int).QuoRem(scaled, den, new(big.Int))
	exp := int64(e) - int64(c.prec) + 1
	if r.Sign() == 0 {
		// Точное частное: нормализуем хвостовые нули (python: 1/4 → 0.25).
		ten := big.NewInt(10)
		zero := new(big.Int)
		for {
			qq, rr := new(big.Int).QuoRem(q, ten, new(big.Int))
			if rr.Cmp(zero) != 0 || qq.Sign() == 0 {
				break
			}
			q = qq
			exp++
		}
	} else {
		// HALF_EVEN по остатку.
		twor := new(big.Int).Lsh(new(big.Int).Set(r), 1)
		cmp := twor.Cmp(den)
		if cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
			q.Add(q, big.NewInt(1))
		}
	}
	if sign < 0 {
		q.Neg(q)
	}
	result := decimal.NewFromBigInt(q, int32(exp))
	return c.round(result)
}

func pow10(n int64) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(n), nil)
}

// FormatF — format(d,'f') CPython: полная десятичная запись с сохранением
// шкалы (Decimal('40.00') → "40.00"). В отличие от shopspring String(),
// хвостовые нули не срезаются.
func FormatF(d decimal.Decimal) string {
	if d.IsZero() {
		if d.IsNegative() {
			// Decimal('-0.00') → "-0.00" в python; shopspring теряет знак нуля.
			exp := int(d.Exponent())
			if exp < 0 {
				return "-0." + repeat("0", -exp)
			}
			return "-" + repeat("0", exp+1)
		}
		exp := int(d.Exponent())
		if exp < 0 {
			return "0." + repeat("0", -exp)
		}
		return repeat("0", exp+1)
	}
	neg := d.IsNegative()
	digits := new(big.Int).Abs(d.Coefficient()).Text(10)
	exp := int(d.Exponent())
	var out string
	if exp >= 0 {
		out = digits + repeat("0", exp)
	} else {
		point := len(digits) + exp
		if point > 0 {
			out = digits[:point] + "." + digits[point:]
		} else {
			out = "0." + repeat("0", -point) + digits
		}
	}
	if neg {
		out = "-" + out
	}
	return out
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}

// DecimalText — порт decimal_text/format(v,'f') из обработчика:
// '0' для нуля, иначе без хвостовых нулей после точки.
func DecimalText(v decimal.Decimal) string {
	if v.IsZero() {
		return "0"
	}
	s := FormatF(v)
	if indexByte(s, '.') >= 0 {
		s = trimRightZeros(s)
	}
	return s
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func trimRightZeros(s string) string {
	for len(s) > 0 && s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if len(s) > 0 && s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}
