package rules

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
)

// ruleBlock — конструктор кодов ошибок rule_runtime.
func rb(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

// Formula — порт rule_runtime.formula: безопасная арифметика Decimal без eval.
// precision nil → контекст по умолчанию CPython (28 значащих цифр).
func Formula(expression string, inputs map[string]any, precision *int) (decimal.Decimal, error) {
	if len(expression) == 0 || len(expression) > 800 {
		return decimal.Zero, rb("invalid_formula")
	}
	p := &exprParser{s: expression}
	node, err := p.parseExpr()
	if err != nil {
		return decimal.Zero, err
	}
	p.skipWS()
	if p.pos < len(p.s) {
		return decimal.Zero, rb("invalid_formula")
	}
	if p.nodes > 120 {
		return decimal.Zero, rb("formula_too_complex")
	}
	prec := 28
	if precision != nil {
		prec = *precision
	}
	ctx := NewCtx(prec)
	result, err := node.eval(ctx, inputs)
	if err != nil {
		return decimal.Zero, err
	}
	abs := result.Abs()
	if abs.GreaterThan(decimal.RequireFromString("1e18")) {
		return decimal.Zero, rb("formula_out_of_range")
	}
	return result, nil
}

// FormulaNames — имена переменных и литеральные константы выражения
// (порт ast.walk Name/Constant из vor_calculation).
func FormulaNames(expression string) (vars []string, consts []string, err error) {
	p := &exprParser{s: expression}
	node, err := p.parseExpr()
	if err != nil {
		return nil, nil, err
	}
	seenV := map[string]bool{}
	seenC := map[string]bool{}
	var walk func(n exprNode)
	walk = func(n exprNode) {
		switch t := n.(type) {
		case *nameNode:
			if !seenV[t.name] {
				seenV[t.name] = true
				vars = append(vars, t.name)
			}
		case *constNode:
			if !seenC[t.text] {
				seenC[t.text] = true
				consts = append(consts, t.text)
			}
		case *unaryNode:
			walk(t.child)
		case *binNode:
			walk(t.left)
			walk(t.right)
		}
	}
	walk(node)
	return vars, consts, nil
}

// FractionEval — порт calculation_chains._fraction: точная рациональная
// арифметика по AST (inputs — десятичные строки).
func FractionEval(expression string, inputs map[string]string) (*big.Rat, error) {
	p := &exprParser{s: expression}
	node, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.pos < len(p.s) {
		return nil, rb("formula_invalid")
	}
	return node.rat(inputs)
}

// ---- парсер арифметических выражений ----

type exprNode interface {
	eval(ctx *Ctx, inputs map[string]any) (decimal.Decimal, error)
	rat(inputs map[string]string) (*big.Rat, error)
}

type constNode struct{ text string }
type nameNode struct{ name string }
type unaryNode struct {
	op    byte // '+' '-'
	child exprNode
}
type binNode struct {
	op          byte // '+' '-' '*' '/'
	left, right exprNode
}

type exprParser struct {
	s     string
	pos   int
	nodes int
}

func (p *exprParser) skipWS() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *exprParser) parseExpr() (exprNode, error) {
	node, err := p.parseTerm()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWS()
		if p.pos >= len(p.s) || (p.s[p.pos] != '+' && p.s[p.pos] != '-') {
			return node, nil
		}
		op := p.s[p.pos]
		p.pos++
		right, err := p.parseTerm()
		if err != nil {
			return nil, err
		}
		p.nodes += 2 // BinOp + оператор, как в ast.walk
		node = &binNode{op: op, left: node, right: right}
	}
}

func (p *exprParser) parseTerm() (exprNode, error) {
	node, err := p.parseFactor()
	if err != nil {
		return nil, err
	}
	for {
		p.skipWS()
		if p.pos >= len(p.s) || (p.s[p.pos] != '*' && p.s[p.pos] != '/') {
			return node, nil
		}
		op := p.s[p.pos]
		p.pos++
		right, err := p.parseFactor()
		if err != nil {
			return nil, err
		}
		p.nodes += 2
		node = &binNode{op: op, left: node, right: right}
	}
}

func (p *exprParser) parseFactor() (exprNode, error) {
	p.skipWS()
	if p.pos >= len(p.s) {
		return nil, rb("invalid_formula")
	}
	c := p.s[p.pos]
	if c == '+' || c == '-' {
		p.pos++
		child, err := p.parseFactor()
		if err != nil {
			return nil, err
		}
		p.nodes += 2 // UnaryOp + оператор
		return &unaryNode{op: c, child: child}, nil
	}
	if c == '(' {
		p.pos++
		node, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.skipWS()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return nil, rb("invalid_formula")
		}
		p.pos++
		return node, nil
	}
	if c >= '0' && c <= '9' || c == '.' {
		start := p.pos
		for p.pos < len(p.s) && (isDigit(p.s[p.pos]) || p.s[p.pos] == '.') {
			p.pos++
		}
		// Экспоненциальная запись литерала (python float-константа).
		if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
			save := p.pos
			p.pos++
			if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
				p.pos++
			}
			expStart := p.pos
			for p.pos < len(p.s) && isDigit(p.s[p.pos]) {
				p.pos++
			}
			if p.pos == expStart {
				p.pos = save
			}
		}
		text := p.s[start:p.pos]
		p.nodes++
		return &constNode{text: text}, nil
	}
	if isNameStart(c) {
		start := p.pos
		for p.pos < len(p.s) && isNameChar(p.s[p.pos]) {
			p.pos++
		}
		p.nodes++
		return &nameNode{name: p.s[start:p.pos]}, nil
	}
	return nil, rb("invalid_formula")
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isNameStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}
func isNameChar(c byte) bool { return isNameStart(c) || isDigit(c) }

func (n *constNode) eval(ctx *Ctx, _ map[string]any) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(n.text)
	if err != nil {
		return decimal.Zero, rb("invalid_formula")
	}
	return d, nil
}

func (n *constNode) rat(_ map[string]string) (*big.Rat, error) {
	r, ok := new(big.Rat).SetString(n.text)
	if !ok {
		return nil, rb("formula_invalid")
	}
	return r, nil
}

func (n *nameNode) eval(_ *Ctx, inputs map[string]any) (decimal.Decimal, error) {
	v, ok := inputs[n.name]
	if !ok || v == nil {
		return decimal.Zero, rb("missing_numeric_input")
	}
	return contracts.Number(v)
}

func (n *nameNode) rat(inputs map[string]string) (*big.Rat, error) {
	v, ok := inputs[n.name]
	if !ok {
		return nil, rb("formula_invalid")
	}
	r, ok := new(big.Rat).SetString(v)
	if !ok {
		return nil, rb("formula_invalid")
	}
	return r, nil
}

func (n *unaryNode) eval(ctx *Ctx, inputs map[string]any) (decimal.Decimal, error) {
	v, err := n.child.eval(ctx, inputs)
	if err != nil {
		return decimal.Zero, err
	}
	if n.op == '-' {
		return v.Neg(), nil
	}
	return v, nil
}

func (n *unaryNode) rat(inputs map[string]string) (*big.Rat, error) {
	v, err := n.child.rat(inputs)
	if err != nil {
		return nil, err
	}
	if n.op == '-' {
		return v.Neg(v), nil
	}
	return v, nil
}

func (n *binNode) eval(ctx *Ctx, inputs map[string]any) (decimal.Decimal, error) {
	a, err := n.left.eval(ctx, inputs)
	if err != nil {
		return decimal.Zero, err
	}
	b, err := n.right.eval(ctx, inputs)
	if err != nil {
		return decimal.Zero, err
	}
	switch n.op {
	case '+':
		return ctx.Add(a, b), nil
	case '-':
		return ctx.Sub(a, b), nil
	case '*':
		return ctx.Mul(a, b), nil
	case '/':
		if b.IsZero() {
			return decimal.Zero, rb("zero_denominator")
		}
		return ctx.Div(a, b), nil
	}
	return decimal.Zero, rb("invalid_formula_operation")
}

func (n *binNode) rat(inputs map[string]string) (*big.Rat, error) {
	a, err := n.left.rat(inputs)
	if err != nil {
		return nil, err
	}
	b, err := n.right.rat(inputs)
	if err != nil {
		return nil, err
	}
	r := new(big.Rat)
	switch n.op {
	case '+':
		return r.Add(a, b), nil
	case '-':
		return r.Sub(a, b), nil
	case '*':
		return r.Mul(a, b), nil
	case '/':
		if b.Sign() == 0 {
			return nil, rb("formula_invalid")
		}
		return r.Quo(a, b), nil
	}
	return nil, rb("formula_invalid")
}

var _ = strconv.Itoa
var _ = strings.TrimSpace
