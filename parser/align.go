// Copyright 2026 Google LLC (grammar structure ported from GoogleSQL,
// googlesql/parser/googlesql.tm, Apache License 2.0).

package parser

import (
	"strings"

	"github.com/sqlc-dev/zetajones/ast"
	"github.com/sqlc-dev/zetajones/token"
)

// parseAlignOperator parses "ALIGN ( [TIMESTAMP expr [AS alias]] PERIOD expr
// [ORIGIN expr] [OUTPUT WITHIN range] [PARTITION BY ...] [METRICS ...] )
// [[AS] alias]"; see align_operator in googlesql.tm. ALIGN is the next token.
func (p *parser) parseAlignOperator() (*ast.AlignOperator, error) {
	alignTok := p.advance() // ALIGN
	if _, err := p.expect(token.LPAREN, `"("`); err != nil {
		return nil, err
	}
	op := &ast.AlignOperator{}
	if isKeyword(p.peek(), "TIMESTAMP") {
		p.advance()
		ts, err := p.parseExpressionWithOptAlias()
		if err != nil {
			return nil, err
		}
		op.Timestamp = ts
	}
	if _, err := p.expectKeyword("PERIOD"); err != nil {
		return nil, err
	}
	period, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	op.Period = period
	if originTok := p.peek(); isKeyword(originTok, "ORIGIN") {
		p.advance()
		expr, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		origin := &ast.AlignOriginExpression{Span: span(originTok.Pos, p.extEnd(expr)), Expr: expr}
		// An unquoted, unparenthesized EPOCH is the epoch origin; see
		// origin_expression in googlesql.tm.
		if path, ok := expr.(*ast.PathExpression); ok && len(path.Names) == 1 &&
			p.extStart(expr) == expr.Pos() && strings.EqualFold(path.Names[0].Name, "EPOCH") &&
			p.sql[path.Names[0].Pos()] != '`' {
			origin.Expr = nil
			origin.IsEpoch = true
		}
		op.Origin = origin
	}
	if isKeyword(p.peek(), "OUTPUT") {
		p.advance()
		if _, err := p.expectKeyword("WITHIN"); err != nil {
			return nil, err
		}
		within, err := p.parseWithinRangeClause()
		if err != nil {
			return nil, err
		}
		op.Within = within
	}
	if partTok := p.peek(); isKeyword(partTok, "PARTITION") {
		p.advance()
		if _, err := p.expectKeyword("BY"); err != nil {
			return nil, err
		}
		pb := &ast.PartitionByWithOptAlias{}
		for {
			e, err := p.parseExpressionWithOptAlias()
			if err != nil {
				return nil, err
			}
			pb.Exprs = append(pb.Exprs, e)
			if p.peek().Kind != token.COMMA {
				break
			}
			p.advance()
		}
		pb.Span = span(partTok.Pos, pb.Exprs[len(pb.Exprs)-1].End())
		op.PartitionBy = pb
	}
	if metricsTok := p.peek(); isKeyword(metricsTok, "METRICS") {
		p.advance()
		mc := &ast.MetricsClause{}
		for {
			e, err := p.parseExpressionWithRequiredAlias()
			if err != nil {
				return nil, err
			}
			mc.Metrics = append(mc.Metrics, e)
			if p.peek().Kind != token.COMMA {
				break
			}
			p.advance()
		}
		mc.Span = span(metricsTok.Pos, mc.Metrics[len(mc.Metrics)-1].End())
		op.Metrics = mc
	}
	desc := `")"`
	if op.Origin != nil && op.Within == nil && op.PartitionBy == nil && op.Metrics == nil {
		// After ORIGIN expr, the LALR parser lists the remaining clauses.
		desc = `")" or keyword METRICS or keyword OUTPUT or keyword PARTITION`
	}
	rparen, err := p.expect(token.RPAREN, desc)
	if err != nil {
		return nil, err
	}
	op.Span = span(alignTok.Pos, rparen.End)
	alias, err := p.parseOptionalAlias()
	if err != nil {
		return nil, err
	}
	if alias != nil {
		op.Alias = alias
		op.Stop = alias.End()
	}
	return op, nil
}

// parseExpressionWithRequiredAlias parses "expression [AS] alias"; a missing
// alias is an error at the end of the expression. See expression_with_alias
// in googlesql.tm.
func (p *parser) parseExpressionWithRequiredAlias() (*ast.ExpressionWithAlias, error) {
	expr, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	alias, err := p.parseOptionalAlias()
	if err != nil {
		return nil, err
	}
	if alias == nil {
		return nil, p.errorf(p.extEnd(expr), "Syntax error: Expected alias")
	}
	return &ast.ExpressionWithAlias{Span: span(p.extStart(expr), alias.End()), Expression: expr, Alias: alias}, nil
}

// atPrecedingOrFollowing reports whether the next token is PRECEDING or
// FOLLOWING.
func (p *parser) atPrecedingOrFollowing() bool {
	return isKeyword(p.peek(), "PRECEDING") || isKeyword(p.peek(), "FOLLOWING")
}

// parseWithinBound parses a within_clause_bound_expression: "UNBOUNDED
// {PRECEDING|FOLLOWING}", "expr PERIOD {PRECEDING|FOLLOWING}", "expr
// {PRECEDING|FOLLOWING}" or a bare timestamp expression.
func (p *parser) parseWithinBound() (*ast.AlignWithinBoundExpr, error) {
	if tok := p.peek(); isKeyword(tok, "UNBOUNDED") {
		p.advance()
		dir, err := p.parseAlignDirection()
		if err != nil {
			return nil, err
		}
		return &ast.AlignWithinBoundExpr{Span: span(tok.Pos, p.prevEnd()), BoundType: "UNBOUNDED " + dir}, nil
	}
	expr, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	bound := &ast.AlignWithinBoundExpr{Span: span(p.extStart(expr), p.extEnd(expr)), Expr: expr, BoundType: "TIMESTAMP"}
	switch {
	case isKeyword(p.peek(), "PERIOD"):
		p.advance()
		dir, err := p.parseAlignDirection()
		if err != nil {
			return nil, err
		}
		bound.BoundType = "PERIOD " + dir
		bound.Stop = p.prevEnd()
	case p.atPrecedingOrFollowing():
		bound.BoundType = "INTERVAL " + strings.ToUpper(p.advance().Image)
		bound.Stop = p.prevEnd()
	}
	return bound, nil
}

// parseAlignDirection consumes PRECEDING or FOLLOWING and returns it
// upper-cased.
func (p *parser) parseAlignDirection() (string, error) {
	if !p.atPrecedingOrFollowing() {
		return "", p.errorf(p.peek().Pos, "Syntax error: Expected keyword FOLLOWING or keyword PRECEDING but got %s", describeToken(p.peek()))
	}
	return strings.ToUpper(p.advance().Image), nil
}

// parseWithinRangeClause parses a within_range_clause; see googlesql.tm.
func (p *parser) parseWithinRangeClause() (*ast.AlignWithinClause, error) {
	start := p.peek().Pos
	clause := &ast.AlignWithinClause{}
	if isKeyword(p.peek(), "RANGE") {
		p.advance()
		switch {
		case isKeyword(p.peek(), "FROM"):
			p.advance()
			low, err := p.parseWithinBound()
			if err != nil {
				return nil, err
			}
			clause.Lower = low
			if isKeyword(p.peek(), "TO") {
				p.advance()
				high, err := p.parseWithinBound()
				if err != nil {
					return nil, err
				}
				clause.Upper = high
			}
		case isKeyword(p.peek(), "TO"):
			p.advance()
			high, err := p.parseWithinBound()
			if err != nil {
				return nil, err
			}
			clause.Upper = high
		default:
			return nil, p.errorf(p.peek().Pos, "Syntax error: Expected keyword FROM or keyword TO but got %s", describeToken(p.peek()))
		}
		clause.Span = span(start, p.prevEnd())
		return clause, nil
	}
	var bound *ast.AlignWithinBoundExpr
	if tok := p.peek(); isKeyword(tok, "UNBOUNDED") {
		p.advance()
		dir, err := p.parseAlignDirection()
		if err != nil {
			return nil, err
		}
		bound = &ast.AlignWithinBoundExpr{BoundType: "UNBOUNDED " + dir}
	} else {
		expr, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		kind, dir := "INTERVAL", "PRECEDING"
		if isKeyword(p.peek(), "PERIOD") {
			p.advance()
			kind = "PERIOD"
		}
		if p.atPrecedingOrFollowing() {
			dir = strings.ToUpper(p.advance().Image)
		}
		bound = &ast.AlignWithinBoundExpr{Expr: expr, BoundType: kind + " " + dir}
	}
	bound.Span = span(start, p.prevEnd())
	clause.Span = bound.Span
	if strings.HasSuffix(bound.BoundType, "PRECEDING") {
		clause.Lower = bound
	} else {
		clause.Upper = bound
	}
	return clause, nil
}

// parseWithinClause parses "WITHIN ( within_range_clause )" or "WITHIN ( )";
// see within_clause in googlesql.tm. WITHIN is the next token.
func (p *parser) parseWithinClause() (*ast.AlignWithinClause, error) {
	withinTok := p.advance() // WITHIN
	lparen, err := p.expect(token.LPAREN, `"("`)
	if err != nil {
		return nil, err
	}
	if rparen := p.peek(); rparen.Kind == token.RPAREN {
		p.advance()
		return &ast.AlignWithinClause{
			Span:  span(withinTok.Pos, rparen.End),
			Lower: &ast.AlignWithinBoundExpr{Span: span(lparen.End, lparen.End), BoundType: "UNBOUNDED PRECEDING"},
			Upper: &ast.AlignWithinBoundExpr{Span: span(rparen.Pos, rparen.Pos), BoundType: "UNBOUNDED FOLLOWING"},
		}, nil
	}
	clause, err := p.parseWithinRangeClause()
	if err != nil {
		return nil, err
	}
	rparen, err := p.expect(token.RPAREN, `")"`)
	if err != nil {
		return nil, err
	}
	clause.Span = span(withinTok.Pos, rparen.End)
	return clause, nil
}
