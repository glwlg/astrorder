package noosphere

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// This is an interpreter for a closed, finite expression language, not a Go
// compiler. No variables except numeric inputs, no calls, loops or I/O.
func calculate(node ast.Expr, x, y float64, depth int) (float64, error) {
	if depth > 24 {
		return 0, ErrInvalidInput
	}
	switch n := node.(type) {
	case *ast.ParenExpr:
		return calculate(n.X, x, y, depth+1)
	case *ast.BasicLit:
		if n.Kind == token.INT || n.Kind == token.FLOAT {
			return strconv.ParseFloat(n.Value, 64)
		}
	case *ast.Ident:
		switch n.Name {
		case "x":
			return x, nil
		case "y":
			return y, nil
		}
	case *ast.UnaryExpr:
		v, err := calculate(n.X, x, y, depth+1)
		if n.Op == token.SUB {
			return -v, err
		}
		if n.Op == token.ADD {
			return v, err
		}
	case *ast.BinaryExpr:
		left, err := calculate(n.X, x, y, depth+1)
		if err != nil {
			return 0, err
		}
		right, err := calculate(n.Y, x, y, depth+1)
		if err != nil {
			return 0, err
		}
		switch n.Op {
		case token.ADD:
			return left + right, nil
		case token.SUB:
			return left - right, nil
		case token.MUL:
			return left * right, nil
		case token.QUO:
			if right != 0 {
				return left / right, nil
			}
		}
	}
	return 0, ErrInvalidInput
}

// Arguments and program are untrusted even on replay. The size limits bound
// parser cost; Go regexp runs in linear time and returns only the first match.
func runPrototype(ctx context.Context, kind, program, input string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(program) == 0 || len(program) > 256 || len(input) > 1024 {
		return "", ErrInvalidInput
	}
	switch kind {
	case "extract":
		re, err := regexp.Compile(program)
		if err == nil {
			return re.FindString(input), nil
		}
	case "formula":
		left, right, ok := strings.Cut(input, ",")
		if !ok {
			right = "0"
		}
		x, xerr := strconv.ParseFloat(strings.TrimSpace(left), 64)
		y, yerr := strconv.ParseFloat(strings.TrimSpace(right), 64)
		if xerr != nil || yerr != nil || math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			return "", ErrInvalidInput
		}
		node, err := parser.ParseExpr(program)
		if err != nil {
			return "", ErrInvalidInput
		}
		v, err := calculate(node, x, y, 0)
		if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			return strconv.FormatFloat(v, 'g', 12, 64), nil
		}
	}
	return "", ErrInvalidInput
}

type studyCase struct {
	Input *string `json:"input"`
	Want  *string `json:"want"`
}

type studyProposal struct {
	Method  string      `json:"method"`
	Limits  string      `json:"limits"`
	Kind    string      `json:"kind"`
	Program string      `json:"program,omitempty"`
	Output  string      `json:"output,omitempty"`
	Cases   []studyCase `json:"cases,omitempty"`
}

func (p studyProposal) verify(ctx context.Context, allowed bool, nativeAgent bool) (string, []string, error) {
	if strings.TrimSpace(p.Method) == "" || strings.TrimSpace(p.Limits) == "" || len(p.Method) > 16000 || len(p.Limits) > 2400 || len(p.Program) > 24000 || len(p.Output) > 16000 {
		return "", nil, ErrInvalidInput
	}
	switch p.Kind {
	case "note":
		if p.Program != "" || p.Output != "" || len(p.Cases) != 0 {
			return "", nil, ErrInvalidInput
		}
		return "研究笔记", nil, nil
	case "source":
		if strings.TrimSpace(p.Program) == "" || len(p.Cases) != 0 {
			return "", nil, ErrInvalidInput
		}
		if strings.TrimSpace(p.Output) != "" {
			if !nativeAgent {
				return "", nil, ErrInvalidInput
			}
			return "源码原型 · Agent 已验", nil, nil
		}
		return "源码草稿 · 未执行", nil, nil
	case "experiment":
		if !nativeAgent || (strings.TrimSpace(p.Program) == "" && strings.TrimSpace(p.Output) == "") || len(p.Cases) != 0 {
			return "", nil, ErrInvalidInput
		}
		if strings.TrimSpace(p.Output) != "" {
			return "Agent 实测验证", nil, nil
		}
		return "Agent 原型实验", nil, nil
	case "formula", "extract":
		if p.Output != "" || len(p.Cases) < 1 || len(p.Cases) > 6 || len(p.Program) == 0 || len(p.Program) > 256 {
			return "", nil, ErrInvalidInput
		}
	default:
		return "", nil, ErrInvalidInput
	}
	for _, sample := range p.Cases {
		if sample.Input == nil || sample.Want == nil || len(*sample.Want) > 1024 || len(*sample.Input) > 1024 {
			return "", nil, ErrInvalidInput
		}
	}
	if !allowed {
		return "未授权实验 · 未执行", nil, nil
	}
	status := "样例通过"
	results := make([]string, 0, len(p.Cases))
	for _, sample := range p.Cases {
		got, err := runPrototype(ctx, p.Kind, p.Program, *sample.Input)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", nil, err
		}
		if err != nil {
			status, got = "样例失败", "表达式或输入不受支持"
		} else if got != *sample.Want {
			status = "样例失败"
		}
		results = append(results, got)
	}
	return status, results, ctx.Err()
}
