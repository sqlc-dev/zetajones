// Graph DML operators (INSERT, SET, REMOVE, DELETE); grammar structure ported
// from GoogleSQL googlesql/parser/googlesql.tm (Apache License 2.0).

package parser

import (
	"github.com/sqlc-dev/zetajones/ast"
	"github.com/sqlc-dev/zetajones/token"
)

// atGraphDmlOperator reports whether the next tokens begin a graph DML
// operator; see graph_dml_operator in googlesql.tm.
func (p *parser) atGraphDmlOperator() bool {
	tok := p.peek()
	switch {
	case isKeyword(tok, "INSERT"), isKeyword(tok, "SET"), isKeyword(tok, "REMOVE"), isKeyword(tok, "DELETE"):
		return true
	case isKeyword(tok, "DETACH"), isKeyword(tok, "NODETACH"):
		return isKeyword(p.peekAt(1), "DELETE")
	}
	return false
}

// parseGraphDmlOperator parses one graph DML operator.
func (p *parser) parseGraphDmlOperator() (ast.Node, error) {
	tok := p.peek()
	switch {
	case isKeyword(tok, "INSERT"):
		return p.parseGqlInsert()
	case isKeyword(tok, "SET"):
		return p.parseGqlSet()
	case isKeyword(tok, "REMOVE"):
		return p.parseGqlRemove()
	default:
		return p.parseGqlDelete()
	}
}

// parseGqlInsert parses "INSERT graph_insert_path_pattern, ..."; see
// graph_insert_operator in googlesql.tm.
func (p *parser) parseGqlInsert() (*ast.GqlInsert, error) {
	insertTok := p.advance() // INSERT
	ins := &ast.GqlInsert{}
	for {
		pat, err := p.parseGraphInsertPathPattern()
		if err != nil {
			return nil, err
		}
		ins.Patterns = append(ins.Patterns, pat)
		if p.peek().Kind != token.COMMA {
			break
		}
		p.advance()
	}
	ins.Span = span(insertTok.Pos, ins.Patterns[len(ins.Patterns)-1].End())
	return ins, nil
}

// parseGraphInsertPathPattern parses "node (edge node)*"; see
// graph_insert_path_pattern in googlesql.tm.
func (p *parser) parseGraphInsertPathPattern() (*ast.GraphInsertPathPattern, error) {
	node, err := p.parseGraphInsertNodePattern()
	if err != nil {
		return nil, err
	}
	pat := &ast.GraphInsertPathPattern{Elements: []ast.Node{node}}
	for {
		var edge *ast.GraphInsertEdgePattern
		switch {
		case p.peek().Kind == token.LT && p.peekAt(1).Kind == token.MINUS && p.peekAt(2).Kind == token.LBRACKET:
			lt := p.advance()
			p.advance() // -
			p.advance() // [
			filler, err := p.parseGraphInsertElementPatternFiller()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(token.RBRACKET, `"]"`); err != nil {
				return nil, err
			}
			minus, err := p.expect(token.MINUS, `"-"`)
			if err != nil {
				return nil, err
			}
			edge = &ast.GraphInsertEdgePattern{Span: span(lt.Pos, minus.End), Filler: filler, Orientation: "LEFT"}
		case p.peek().Kind == token.MINUS && p.peekAt(1).Kind == token.LBRACKET:
			minus := p.advance()
			p.advance() // [
			filler, err := p.parseGraphInsertElementPatternFiller()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(token.RBRACKET, `"]"`); err != nil {
				return nil, err
			}
			arrow := p.peek()
			if arrow.Kind != token.ARROW {
				return nil, p.errorf(arrow.Pos, "Syntax error: Expected -> but got %s", describeToken(arrow))
			}
			p.advance()
			edge = &ast.GraphInsertEdgePattern{Span: span(minus.Pos, arrow.End), Filler: filler, Orientation: "RIGHT"}
		}
		if edge == nil {
			break
		}
		node, err := p.parseGraphInsertNodePattern()
		if err != nil {
			return nil, err
		}
		pat.Elements = append(pat.Elements, edge, node)
	}
	pat.Span = span(pat.Elements[0].Pos(), pat.Elements[len(pat.Elements)-1].End())
	return pat, nil
}

// parseGraphInsertNodePattern parses "( filler )"; see
// graph_insert_node_pattern in googlesql.tm.
func (p *parser) parseGraphInsertNodePattern() (*ast.GraphInsertNodePattern, error) {
	lparen, err := p.expect(token.LPAREN, `"("`)
	if err != nil {
		return nil, err
	}
	filler, err := p.parseGraphInsertElementPatternFiller()
	if err != nil {
		return nil, err
	}
	rparen, err := p.expect(token.RPAREN, `")"`)
	if err != nil {
		return nil, err
	}
	return &ast.GraphInsertNodePattern{Span: span(lparen.Pos, rparen.End), Filler: filler}, nil
}

// parseGraphInsertElementPatternFiller parses "[name] [IS label_expr]
// [{props}]"; see graph_insert_element_pattern_filler in googlesql.tm.
func (p *parser) parseGraphInsertElementPatternFiller() (*ast.GraphInsertElementPatternFiller, error) {
	start := p.peek().Pos
	filler := &ast.GraphInsertElementPatternFiller{Span: span(start, start)}
	if t := p.peek(); (t.Kind == token.IDENT && !p.isReserved(t)) || t.Kind == token.QUOTED_IDENT {
		filler.Name = p.parseIdentifierToken(p.advance())
		filler.Stop = filler.Name.End()
	}
	if isKeyword(p.peek(), "IS") || p.peek().Kind == token.COLON {
		lf, err := p.parseGraphLabelFilter()
		if err != nil {
			return nil, err
		}
		filler.Label = lf
		filler.Stop = lf.End()
	}
	if p.peek().Kind == token.LBRACE {
		ps, err := p.parseGraphPropertySpecification()
		if err != nil {
			return nil, err
		}
		filler.PropSpec = ps
		filler.Stop = ps.End()
	}
	return filler, nil
}

// parseGqlSet parses "SET item, ..."; see graph_set_operator in googlesql.tm.
func (p *parser) parseGqlSet() (*ast.GqlSet, error) {
	setTok := p.advance() // SET
	set := &ast.GqlSet{}
	for {
		item, err := p.parseGqlSetItem()
		if err != nil {
			return nil, err
		}
		set.Items = append(set.Items, item)
		if p.peek().Kind != token.COMMA {
			break
		}
		p.advance()
	}
	set.Span = span(setTok.Pos, set.Items[len(set.Items)-1].End())
	return set, nil
}

func (p *parser) parseGqlSetItem() (ast.Node, error) {
	// identifier (IS | :) identifier is a label item.
	if (isKeyword(p.peekAt(1), "IS") || p.peekAt(1).Kind == token.COLON) && p.peek().Kind != token.DOT {
		elem, err := p.parseIdentifier()
		if err != nil {
			return nil, err
		}
		p.advance() // IS or :
		label, err := p.parseIdentifier()
		if err != nil {
			return nil, err
		}
		return &ast.GqlSetLabelItem{Span: span(elem.Pos(), label.End()), Element: elem, Label: label}, nil
	}
	path, err := p.parsePathExpression()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(token.EQ, `"="`); err != nil {
		return nil, err
	}
	if p.peek().Kind == token.LBRACE && len(path.Names) == 1 {
		elem := path.Names[0]
		if rbrace := p.peekAt(1); rbrace.Kind == token.RBRACE {
			p.advance()
			p.advance()
			return &ast.GqlSetAllPropertiesItem{Span: span(elem.Pos(), rbrace.End), Element: elem}, nil
		}
		spec, err := p.parseGraphPropertySpecification()
		if err != nil {
			return nil, err
		}
		return &ast.GqlSetAllPropertiesItem{Span: span(elem.Pos(), spec.End()), Element: elem, PropSpec: spec}, nil
	}
	value, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	return &ast.GqlSetPropertyItem{Span: span(path.Pos(), p.extEnd(value)), Path: path, Value: value}, nil
}

// parseGqlRemove parses "REMOVE item, ..."; see graph_remove_operator in
// googlesql.tm.
func (p *parser) parseGqlRemove() (*ast.GqlRemove, error) {
	removeTok := p.advance() // REMOVE
	rem := &ast.GqlRemove{}
	for {
		var item ast.Node
		if isKeyword(p.peekAt(1), "IS") || p.peekAt(1).Kind == token.COLON {
			elem, err := p.parseIdentifier()
			if err != nil {
				return nil, err
			}
			p.advance() // IS or :
			label, err := p.parseIdentifier()
			if err != nil {
				return nil, err
			}
			item = &ast.GqlRemoveLabelItem{Span: span(elem.Pos(), label.End()), Element: elem, Label: label}
		} else {
			path, err := p.parsePathExpression()
			if err != nil {
				return nil, err
			}
			item = &ast.GqlRemovePropertyItem{Span: path.Span, Path: path}
		}
		rem.Items = append(rem.Items, item)
		if p.peek().Kind != token.COMMA {
			break
		}
		p.advance()
	}
	rem.Span = span(removeTok.Pos, rem.Items[len(rem.Items)-1].End())
	return rem, nil
}

// parseGqlDelete parses "[DETACH|NODETACH] DELETE elem, ..."; see
// graph_delete_operator in googlesql.tm.
func (p *parser) parseGqlDelete() (*ast.GqlDelete, error) {
	start := p.peek()
	del := &ast.GqlDelete{}
	if isKeyword(start, "DETACH") || isKeyword(start, "NODETACH") {
		del.IsDetach = isKeyword(start, "DETACH")
		p.advance()
	}
	if _, err := p.expectKeyword("DELETE"); err != nil {
		return nil, err
	}
	for {
		elem, err := p.parseIdentifier()
		if err != nil {
			return nil, err
		}
		del.Items = append(del.Items, &ast.GqlDeleteItem{Span: elem.Span, Element: elem})
		if p.peek().Kind != token.COMMA {
			break
		}
		p.advance()
	}
	del.Span = span(start.Pos, del.Items[len(del.Items)-1].End())
	return del, nil
}
