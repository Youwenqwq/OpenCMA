package cc

import "fmt"

type program struct {
	tables []constTable
	vars   []globalVar
	funcs  []funcDecl
}

type constTable struct {
	name string
	data []byte
	line int
}

type globalVar struct {
	name    string
	hasInit bool
	initVal byte
	line    int
}

type funcDecl struct {
	name string
	body []stmt
	line int
}

type stmt interface{ stmtNode() }
type expr interface{ exprNode() }

type varDeclStmt struct {
	name string
	init expr // optional
	line int
}
type assignStmt struct {
	name string
	op   tokKind // tokAssign, tokPlusEq, tokMinusEq, tokAmpEq, tokPipeEq, tokCaretEq
	val  expr
	line int
}
type incDecStmt struct {
	name string
	inc  bool
	line int
}
type callStmt struct {
	name string
	args []expr
	line int
}
type ifStmt struct {
	cond expr
	then []stmt
	els  []stmt
	line int
}
type whileStmt struct {
	cond expr
	body []stmt
	line int
}
type forStmt struct {
	init stmt
	cond expr
	post stmt
	body []stmt
	line int
}
type returnStmt struct{ line int }
type breakStmt struct{ line int }
type continueStmt struct{ line int }

func (varDeclStmt) stmtNode()  {}
func (assignStmt) stmtNode()   {}
func (incDecStmt) stmtNode()   {}
func (callStmt) stmtNode()     {}
func (ifStmt) stmtNode()       {}
func (whileStmt) stmtNode()    {}
func (forStmt) stmtNode()      {}
func (returnStmt) stmtNode()   {}
func (breakStmt) stmtNode()    {}
func (continueStmt) stmtNode() {}

type numExpr struct {
	val  byte
	line int
}
type identExpr struct {
	name string
	line int
}
type indexExpr struct {
	arr  string
	idx  expr
	line int
}
type callExpr struct {
	name string
	args []expr
	line int
}
type unaryExpr struct {
	op   tokKind
	x    expr
	line int
}
type binaryExpr struct {
	op          tokKind
	left, right expr
	line        int
}

func (numExpr) exprNode()    {}
func (identExpr) exprNode()  {}
func (indexExpr) exprNode()  {}
func (callExpr) exprNode()   {}
func (unaryExpr) exprNode()  {}
func (binaryExpr) exprNode() {}

type parser struct {
	toks []token
	pos  int
}

func parse(src string) (*program, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	prog := &program{}
	for p.peek().kind != tokEOF {
		switch p.peek().kind {
		case tokConst:
			tbl, err := p.parseConstTable()
			if err != nil {
				return nil, err
			}
			prog.tables = append(prog.tables, tbl)
		case tokUint8:
			gv, err := p.parseGlobalVar()
			if err != nil {
				return nil, err
			}
			prog.vars = append(prog.vars, gv)
		case tokVoid:
			fn, err := p.parseFunc()
			if err != nil {
				return nil, err
			}
			prog.funcs = append(prog.funcs, fn)
		default:
			return nil, fmt.Errorf("line %d: unexpected top-level token %q", p.peek().line, p.peek().text)
		}
	}
	return prog, nil
}

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) next() token {
	t := p.toks[p.pos]
	if p.pos+1 < len(p.toks) {
		p.pos++
	}
	return t
}
func (p *parser) expect(k tokKind) (token, error) {
	t := p.peek()
	if t.kind != k {
		return t, fmt.Errorf("line %d: unexpected token %q", t.line, t.text)
	}
	p.next()
	return t, nil
}

func (p *parser) parseConstTable() (constTable, error) {
	t, _ := p.expect(tokConst)
	if _, err := p.expect(tokUint8); err != nil {
		return constTable{}, err
	}
	name, err := p.expect(tokIdent)
	if err != nil {
		return constTable{}, err
	}
	if _, err := p.expect(tokLBrack); err != nil {
		return constTable{}, err
	}
	if p.peek().kind == tokNum {
		p.next()
	}
	if _, err := p.expect(tokRBrack); err != nil {
		return constTable{}, err
	}
	if _, err := p.expect(tokAssign); err != nil {
		return constTable{}, err
	}
	if _, err := p.expect(tokLBrace); err != nil {
		return constTable{}, err
	}
	var data []byte
	for p.peek().kind != tokRBrace {
		num, err := p.expect(tokNum)
		if err != nil {
			return constTable{}, err
		}
		data = append(data, num.num)
		if p.peek().kind == tokComma {
			p.next()
		} else {
			break
		}
	}
	if _, err := p.expect(tokRBrace); err != nil {
		return constTable{}, err
	}
	if _, err := p.expect(tokSemi); err != nil {
		return constTable{}, err
	}
	return constTable{name: name.text, data: data, line: t.line}, nil
}

func (p *parser) parseGlobalVar() (globalVar, error) {
	t, _ := p.expect(tokUint8)
	name, err := p.expect(tokIdent)
	if err != nil {
		return globalVar{}, err
	}
	gv := globalVar{name: name.text, line: t.line}
	if p.peek().kind == tokAssign {
		p.next()
		num, err := p.expect(tokNum)
		if err != nil {
			return globalVar{}, err
		}
		gv.hasInit = true
		gv.initVal = num.num
	}
	if _, err := p.expect(tokSemi); err != nil {
		return globalVar{}, err
	}
	return gv, nil
}

func (p *parser) parseFunc() (funcDecl, error) {
	t, _ := p.expect(tokVoid)
	name, err := p.expect(tokIdent)
	if err != nil {
		return funcDecl{}, err
	}
	if _, err := p.expect(tokLParen); err != nil {
		return funcDecl{}, err
	}
	if p.peek().kind == tokVoid {
		p.next()
	}
	if _, err := p.expect(tokRParen); err != nil {
		return funcDecl{}, err
	}
	body, err := p.parseBlock()
	if err != nil {
		return funcDecl{}, err
	}
	return funcDecl{name: name.text, body: body, line: t.line}, nil
}

func (p *parser) parseBlock() ([]stmt, error) {
	if _, err := p.expect(tokLBrace); err != nil {
		return nil, err
	}
	var stmts []stmt
	for p.peek().kind != tokRBrace && p.peek().kind != tokEOF {
		s, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, s)
	}
	if _, err := p.expect(tokRBrace); err != nil {
		return nil, err
	}
	return stmts, nil
}

func (p *parser) parseSimpleStmt() (stmt, error) {
	t := p.peek()
	if t.kind == tokUint8 {
		p.next()
		name, err := p.expect(tokIdent)
		if err != nil {
			return nil, err
		}
		var init expr
		if p.peek().kind == tokAssign {
			p.next()
			init, err = p.parseExpr()
			if err != nil {
				return nil, err
			}
		}
		return varDeclStmt{name: name.text, init: init, line: t.line}, nil
	}
	name, err := p.expect(tokIdent)
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokLParen:
		p.next()
		var args []expr
		for p.peek().kind != tokRParen {
			a, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			args = append(args, a)
			if p.peek().kind == tokComma {
				p.next()
			} else {
				break
			}
		}
		if _, err := p.expect(tokRParen); err != nil {
			return nil, err
		}
		return callStmt{name: name.text, args: args, line: name.line}, nil
	case tokPlusPlus:
		p.next()
		return incDecStmt{name: name.text, inc: true, line: name.line}, nil
	case tokMinusMinus:
		p.next()
		return incDecStmt{name: name.text, inc: false, line: name.line}, nil
	case tokAssign, tokPlusEq, tokMinusEq, tokAmpEq, tokPipeEq, tokCaretEq:
		op := p.next().kind
		val, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return assignStmt{name: name.text, op: op, val: val, line: name.line}, nil
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q after %q", p.peek().line, p.peek().text, name.text)
	}
}

func (p *parser) parseStmt() (stmt, error) {
	switch p.peek().kind {
	case tokIf:
		t := p.next()
		if _, err := p.expect(tokLParen); err != nil {
			return nil, err
		}
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokRParen); err != nil {
			return nil, err
		}
		thenB, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		var elseB []stmt
		if p.peek().kind == tokElse {
			p.next()
			elseB, err = p.parseBlock()
			if err != nil {
				return nil, err
			}
		}
		return ifStmt{cond: cond, then: thenB, els: elseB, line: t.line}, nil
	case tokWhile:
		t := p.next()
		if _, err := p.expect(tokLParen); err != nil {
			return nil, err
		}
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokRParen); err != nil {
			return nil, err
		}
		body, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return whileStmt{cond: cond, body: body, line: t.line}, nil
	case tokFor:
		t := p.next()
		if _, err := p.expect(tokLParen); err != nil {
			return nil, err
		}
		var initS stmt
		var err error
		if p.peek().kind != tokSemi {
			initS, err = p.parseSimpleStmt()
			if err != nil {
				return nil, err
			}
		}
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		var condE expr
		if p.peek().kind != tokSemi {
			condE, err = p.parseExpr()
			if err != nil {
				return nil, err
			}
		}
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		var postS stmt
		if p.peek().kind != tokRParen {
			postS, err = p.parseSimpleStmt()
			if err != nil {
				return nil, err
			}
		}
		if _, err := p.expect(tokRParen); err != nil {
			return nil, err
		}
		body, err := p.parseBlock()
		if err != nil {
			return nil, err
		}
		return forStmt{init: initS, cond: condE, post: postS, body: body, line: t.line}, nil
	case tokReturn:
		t := p.next()
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		return returnStmt{line: t.line}, nil
	case tokBreak:
		t := p.next()
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		return breakStmt{line: t.line}, nil
	case tokContinue:
		t := p.next()
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		return continueStmt{line: t.line}, nil
	default:
		s, err := p.parseSimpleStmt()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokSemi); err != nil {
			return nil, err
		}
		return s, nil
	}
}

func (p *parser) parseExpr() (expr, error) { return p.parseEquality() }

func (p *parser) parseEquality() (expr, error) {
	left, err := p.parseBitOr()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokEqEq || p.peek().kind == tokBangEq {
		op := p.next()
		right, err := p.parseBitOr()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseBitOr() (expr, error) {
	left, err := p.parseBitXor()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPipe {
		op := p.next()
		right, err := p.parseBitXor()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseBitXor() (expr, error) {
	left, err := p.parseBitAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokCaret {
		op := p.next()
		right, err := p.parseBitAnd()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseBitAnd() (expr, error) {
	left, err := p.parseShift()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAmp {
		op := p.next()
		right, err := p.parseShift()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseShift() (expr, error) {
	left, err := p.parseAddSub()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokShl {
		op := p.next()
		right, err := p.parseAddSub()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseAddSub() (expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryExpr{op: op.kind, left: left, right: right, line: op.line}
	}
	return left, nil
}

func (p *parser) parseUnary() (expr, error) {
	if p.peek().kind == tokTilde || p.peek().kind == tokBang || p.peek().kind == tokMinus {
		op := p.next()
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryExpr{op: op.kind, x: x, line: op.line}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (expr, error) {
	t := p.peek()
	switch t.kind {
	case tokNum:
		p.next()
		return numExpr{val: t.num, line: t.line}, nil
	case tokLParen:
		p.next()
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tokRParen); err != nil {
			return nil, err
		}
		return e, nil
	case tokIdent:
		p.next()
		if p.peek().kind == tokLParen {
			p.next()
			var args []expr
			for p.peek().kind != tokRParen {
				a, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				args = append(args, a)
				if p.peek().kind == tokComma {
					p.next()
				} else {
					break
				}
			}
			if _, err := p.expect(tokRParen); err != nil {
				return nil, err
			}
			return callExpr{name: t.text, args: args, line: t.line}, nil
		}
		if p.peek().kind == tokLBrack {
			p.next()
			idx, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(tokRBrack); err != nil {
				return nil, err
			}
			return indexExpr{arr: t.text, idx: idx, line: t.line}, nil
		}
		return identExpr{name: t.text, line: t.line}, nil
	default:
		return nil, fmt.Errorf("line %d: unexpected token %q in expression", t.line, t.text)
	}
}
