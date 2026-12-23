package cc

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

type CompiledImage struct {
	Code        []byte
	Tables      map[string]byte
	TableBytes  map[byte]byte
	Vars        map[string]byte
	VarInits    map[byte]byte
	LineMap     map[byte]int // PC address -> 1-based C source line
	SourceLines []string
	ExtMicro    bool
	CodeSize    int
	TableSize   int
	VarSize     int
	FreeBytes   int
	ASMText     string
}

// CompileSource parses and compiles C source text into a TD-CMA image.
func CompileSource(src string, extMicro bool) (*CompiledImage, error) {
	prog, err := parse(src)
	if err != nil {
		return nil, err
	}
	img, err := compile(prog, extMicro)
	if err != nil {
		return nil, err
	}
	img.SourceLines = strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	return img, nil
}

// CompileFile reads, parses, and compiles a .c file into a TD-CMA image.
func CompileFile(path string, extMicro bool) (*CompiledImage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return CompileSource(string(raw), extMicro)
}

type fixup struct {
	offset int
	label  string
}

type loopCtx struct {
	breakLabel    string
	continueLabel string
}

type compiler struct {
	prog      *program
	extMicro  bool
	code      []byte
	comments  map[int]string
	lineMap   map[byte]int
	curLine   int
	labels    map[string]int
	fixups    []fixup
	nextLbl   int
	tables    map[string]byte
	tableData map[string][]byte
	vars      map[string]byte
	varOrder  []string
	varInits  map[string]byte
	funcs     map[string]bool
	hasHelper bool
	retAddr   byte
	usedT0    bool
	loops     []loopCtx
	curFunc   string
	r0Var     string // variable name currently live in R0 (empty if unknown)
	r2Var     string // variable name currently live in R2 (empty if unknown)
}

func compile(prog *program, extMicro bool) (*CompiledImage, error) {
	c := &compiler{
		prog:      prog,
		extMicro:  extMicro,
		comments:  make(map[int]string),
		lineMap:   make(map[byte]int),
		labels:    make(map[string]int),
		tables:    make(map[string]byte),
		tableData: make(map[string][]byte),
		vars:      make(map[string]byte),
		varInits:  make(map[string]byte),
		funcs:     make(map[string]bool),
	}

	// Collect functions, ensure main exists
	var mainFn *funcDecl
	var helpers []funcDecl
	for i := range prog.funcs {
		fn := prog.funcs[i]
		if c.funcs[fn.name] {
			return nil, fmt.Errorf("line %d: duplicate function %q", fn.line, fn.name)
		}
		c.funcs[fn.name] = true
		if fn.name == "main" {
			fcopy := fn
			mainFn = &fcopy
		} else {
			helpers = append(helpers, fn)
		}
	}
	if mainFn == nil {
		return nil, fmt.Errorf("missing void main(void)")
	}
	c.hasHelper = len(helpers) > 0

	// Register global variables
	for _, gv := range prog.vars {
		if _, dup := c.vars[gv.name]; dup {
			return nil, fmt.Errorf("line %d: duplicate variable %q", gv.line, gv.name)
		}
		c.allocVar(gv.name)
		if gv.hasInit {
			c.varInits[gv.name] = gv.initVal
		}
	}

	// Pre-scan local variables in all functions
	for _, fn := range prog.funcs {
		c.collectLocals(fn.name, fn.body)
	}

	// Reserve internal scratch/return slots at the very top of RAM (FF downward)
	// We'll assign concrete addresses after emitting code & tables, using temporary
	// label fixups for both tables and vars!
	for _, tbl := range prog.tables {
		if _, dup := c.tableData[tbl.name]; dup {
			return nil, fmt.Errorf("line %d: duplicate const table %q", tbl.line, tbl.name)
		}
		c.tableData[tbl.name] = tbl.data
	}

	// Emit main() at 00H
	c.curFunc = "main"
	c.labels["fn_main"] = 0
	if err := c.emitBlock(mainFn.body); err != nil {
		return nil, err
	}
	// Ensure main terminates with HLT if last instruction wasn't HLT
	if len(c.code) == 0 || c.code[len(c.code)-1] != 0x50 {
		c.emit1(0x50, "HLT")
	}

	// Emit helper functions
	for _, fn := range helpers {
		c.curFunc = fn.name
		c.setLabel("fn_" + fn.name)
		if err := c.emitBlock(fn.body); err != nil {
			return nil, err
		}
		// Implicit return at end of helper
		c.emit2Label(0xE4, "var___RET", "JMP IND __RET")
	}

	codeSize := len(c.code)

	// Layout tables immediately after code
	tableSize := 0
	tableBytes := make(map[byte]byte)
	cursor := codeSize
	for _, tbl := range prog.tables {
		c.tables[tbl.name] = byte(cursor)
		c.labels["tbl_"+tbl.name] = cursor
		for _, b := range tbl.data {
			if cursor >= 256 {
				return nil, fmt.Errorf("256-byte memory overflow placing table %q (code=%dB)", tbl.name, codeSize)
			}
			tableBytes[byte(cursor)] = b
			cursor++
			tableSize++
		}
	}

	// Allocate variables from 0xFF downward so they never collide with code/tables
	varNames := append([]string(nil), c.varOrder...)
	if c.hasHelper {
		varNames = append(varNames, "__RET")
	}
	if c.usedT0 {
		varNames = append(varNames, "__T0")
	}

	varSize := len(varNames)
	if cursor+varSize > 256 {
		return nil, fmt.Errorf("256-byte memory overflow: code=%dB + tables=%dB + vars=%dB = %dB (> 256B)",
			codeSize, tableSize, varSize, cursor+varSize)
	}

	varStart := 256 - varSize
	varInitsByAddr := make(map[byte]byte)
	for i, name := range varNames {
		addr := byte(varStart + i)
		c.vars[name] = addr
		c.labels["var_"+name] = int(addr)
		if initVal, ok := c.varInits[name]; ok {
			varInitsByAddr[addr] = initVal
		}
	}

	// Patch all label fixups
	for _, fx := range c.fixups {
		target, ok := c.labels[fx.label]
		if !ok {
			return nil, fmt.Errorf("unresolved label %q", fx.label)
		}
		if target < 0 || target > 255 {
			return nil, fmt.Errorf("address out of 8-bit range for %q: %d", fx.label, target)
		}
		c.code[fx.offset] = byte(target)
	}

	img := &CompiledImage{
		Code:       c.code,
		Tables:     c.tables,
		TableBytes: tableBytes,
		Vars:       c.vars,
		VarInits:   varInitsByAddr,
		LineMap:    c.lineMap,
		ExtMicro:   extMicro,
		CodeSize:   codeSize,
		TableSize:  tableSize,
		VarSize:    varSize,
		FreeBytes:  256 - codeSize - tableSize - varSize,
	}
	img.ASMText = c.formatOutput(img)
	return img, nil
}

func (c *compiler) allocVar(name string) {
	if _, exists := c.vars[name]; !exists {
		c.vars[name] = 0
		c.varOrder = append(c.varOrder, name)
	}
}

func (c *compiler) scopedVar(name string) string {
	if _, ok := c.vars[name]; ok {
		return name
	}
	scoped := c.curFunc + "_" + name
	if _, ok := c.vars[scoped]; ok {
		return scoped
	}
	return ""
}

func (c *compiler) collectLocals(fnName string, stmts []stmt) {
	for _, s := range stmts {
		switch st := s.(type) {
		case varDeclStmt:
			c.allocVar(fnName + "_" + st.name)
		case ifStmt:
			c.collectLocals(fnName, st.then)
			c.collectLocals(fnName, st.els)
		case whileStmt:
			c.collectLocals(fnName, st.body)
		case forStmt:
			if st.init != nil {
				c.collectLocals(fnName, []stmt{st.init})
			}
			c.collectLocals(fnName, st.body)
		}
	}
}

func (c *compiler) newLabel(prefix string) string {
	c.nextLbl++
	return fmt.Sprintf("L_%s_%d", prefix, c.nextLbl)
}

func (c *compiler) recordLine(start, count int) {
	if c.curLine <= 0 {
		return
	}
	for i := 0; i < count; i++ {
		if start+i < 256 {
			c.lineMap[byte(start+i)] = c.curLine
		}
	}
}

func (c *compiler) emit1(op byte, comment string) {
	if comment != "" {
		c.comments[len(c.code)] = comment
	}
	c.recordLine(len(c.code), 1)
	c.code = append(c.code, op)
	c.r0Var = ""
}

func (c *compiler) emit2(op, arg byte, comment string) {
	if comment != "" {
		c.comments[len(c.code)] = comment
	}
	c.recordLine(len(c.code), 2)
	c.code = append(c.code, op, arg)
	c.r0Var = ""
}

func (c *compiler) emit2Label(op byte, label, comment string) {
	if comment != "" {
		c.comments[len(c.code)] = comment
	}
	c.recordLine(len(c.code), 2)
	c.code = append(c.code, op, 0)
	c.fixups = append(c.fixups, fixup{offset: len(c.code) - 1, label: label})
	c.r0Var = ""
}

func (c *compiler) emitStoreR0(vname, display string) {
	c.emit2Label(0xD0, "var_"+vname, "STA "+display)
	c.r0Var = vname
}

func (c *compiler) emitLoadR0(vname, display string) {
	if c.r0Var == vname {
		return
	}
	c.emit2Label(0xC0, "var_"+vname, "LAD R0, "+display)
	c.r0Var = vname
}

func (c *compiler) setLabel(name string) {
	c.labels[name] = len(c.code)
	c.r0Var = ""
	c.r2Var = ""
}

func (c *compiler) emitBlock(stmts []stmt) error {
	for _, s := range stmts {
		if err := c.emitStmt(s); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) emitStmt(s stmt) error {
	switch st := s.(type) {
	case varDeclStmt:
		c.curLine = st.line
		vname := c.curFunc + "_" + st.name
		if st.init != nil {
			if err := c.emitExprToR0(st.init); err != nil {
				return err
			}
			c.emitStoreR0(vname, st.name)
		}
		return nil

	case incDecStmt:
		c.curLine = st.line
		vname := c.scopedVar(st.name)
		if vname == "" {
			return fmt.Errorf("line %d: undefined variable %q", st.line, st.name)
		}
		if st.inc && c.r2Var == vname {
			savedR0 := c.r0Var
			c.emit1(0x72, "INC R2")
			c.emit2Label(0xD2, "var_"+vname, "STA R2, "+st.name)
			c.r0Var = savedR0
			c.r2Var = vname
			return nil
		}
		c.emitLoadR0(vname, st.name)
		if st.inc {
			c.emit1(0x70, "INC R0")
		} else if c.extMicro {
			c.emit1(0xB0, "DEC R0 (ext)")
		} else {
			c.emit2(0x63, 0x01, "LDI R3, 01H")
			c.emit1(0x8C, "SUB R0, R3")
		}
		c.emitStoreR0(vname, st.name)
		if c.r2Var == vname {
			c.r2Var = ""
		}
		return nil

	case assignStmt:
		c.curLine = st.line
		vname := c.scopedVar(st.name)
		if vname == "" {
			return fmt.Errorf("line %d: undefined variable %q", st.line, st.name)
		}
		if st.op == tokAssign {
			if err := c.emitExprToR0(st.val); err != nil {
				return err
			}
			c.emitStoreR0(vname, st.name)
			if c.r2Var == vname {
				c.r2Var = ""
			}
			return nil
		}
		var binOp tokKind
		switch st.op {
		case tokPlusEq:
			binOp = tokPlus
		case tokMinusEq:
			binOp = tokMinus
		case tokAmpEq:
			binOp = tokAmp
		case tokPipeEq:
			binOp = tokPipe
		case tokCaretEq:
			binOp = tokCaret
		}
		if err := c.emitBinary(binOp, identExpr{name: st.name, line: st.line}, st.val); err != nil {
			return err
		}
		c.emitStoreR0(vname, st.name)
		return nil

	case callStmt:
		c.curLine = st.line
		switch st.name {
		case "io_out":
			if len(st.args) != 2 {
				return fmt.Errorf("line %d: io_out(port, val) expects 2 args", st.line)
			}
			port, ok := st.args[0].(numExpr)
			if !ok {
				return fmt.Errorf("line %d: io_out port must be a constant", st.line)
			}
			if err := c.emitExprToR0(st.args[1]); err != nil {
				return err
			}
			savedR0 := c.r0Var
			c.emit2(0x30, port.val, fmt.Sprintf("OUT %02XH, R0", port.val))
			c.r0Var = savedR0
			return nil
		case "halt":
			c.emit1(0x50, "HLT")
			return nil
		default:
			if !c.funcs[st.name] || st.name == "main" {
				return fmt.Errorf("line %d: unknown function %q", st.line, st.name)
			}
			if len(st.args) != 0 {
				return fmt.Errorf("line %d: user functions take no args (use globals)", st.line)
			}
			retLbl := c.newLabel("ret")
			c.emit2Label(0x60, retLbl, "LDI R0, "+retLbl)
			c.emit2Label(0xD0, "var___RET", "STA __RET")
			c.emit2Label(0xE0, "fn_"+st.name, "CALL "+st.name)
			c.setLabel(retLbl)
			return nil
		}

	case returnStmt:
		if c.curFunc == "main" {
			c.emit1(0x50, "HLT")
		} else {
			c.emit2Label(0xE4, "var___RET", "RET")
		}
		return nil

	case breakStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("line %d: break outside loop", st.line)
		}
		c.emit2Label(0xE0, c.loops[len(c.loops)-1].breakLabel, "BREAK")
		return nil

	case continueStmt:
		if len(c.loops) == 0 {
			return fmt.Errorf("line %d: continue outside loop", st.line)
		}
		c.emit2Label(0xE0, c.loops[len(c.loops)-1].continueLabel, "CONTINUE")
		return nil

	case ifStmt:
		c.curLine = st.line
		// Peephole: if (x == 0) { break; } -> single BZC breakLabel!
		if len(st.els) == 0 && len(st.then) == 1 && len(c.loops) > 0 {
			if _, isBrk := st.then[0].(breakStmt); isBrk {
				if b, ok := st.cond.(binaryExpr); ok && b.op == tokEqEq {
					if err := c.emitXorOrSingle(b.left, b.right); err != nil {
						return err
					}
					savedR0 := c.r0Var
					c.emit2(0x63, 0x00, "LDI R3, 00H")
					c.emit1(0x8C, "SUB R0, R3")
					c.emit2Label(0xF0, c.loops[len(c.loops)-1].breakLabel, "BZC BREAK")
					c.r0Var = savedR0
					return nil
				}
			}
		}
		elseLbl := c.newLabel("else")
		endLbl := c.newLabel("endif")
		falseTarget := endLbl
		if len(st.els) > 0 {
			falseTarget = elseLbl
		}
		if err := c.emitBranchIfFalse(st.cond, falseTarget); err != nil {
			return err
		}
		if err := c.emitBlock(st.then); err != nil {
			return err
		}
		if len(st.els) > 0 {
			c.emit2Label(0xE0, endLbl, "JMP "+endLbl)
			c.setLabel(elseLbl)
			if err := c.emitBlock(st.els); err != nil {
				return err
			}
		}
		c.setLabel(endLbl)
		return nil

	case whileStmt:
		c.curLine = st.line
		topLbl := c.newLabel("while")
		endLbl := c.newLabel("endwhile")
		c.setLabel(topLbl)
		if err := c.emitBranchIfFalse(st.cond, endLbl); err != nil {
			return err
		}
		c.loops = append(c.loops, loopCtx{breakLabel: endLbl, continueLabel: topLbl})
		if err := c.emitBlock(st.body); err != nil {
			return err
		}
		c.loops = c.loops[:len(c.loops)-1]
		c.emit2Label(0xE0, topLbl, "JMP "+topLbl)
		c.setLabel(endLbl)
		return nil

	case forStmt:
		c.curLine = st.line
		if st.init != nil {
			if err := c.emitStmt(st.init); err != nil {
				return err
			}
		}
		topLbl := c.newLabel("for")
		postLbl := c.newLabel("forpost")
		endLbl := c.newLabel("endfor")
		c.setLabel(topLbl)
		if st.cond != nil {
			if err := c.emitBranchIfFalse(st.cond, endLbl); err != nil {
				return err
			}
		}
		c.loops = append(c.loops, loopCtx{breakLabel: endLbl, continueLabel: postLbl})
		if err := c.emitBlock(st.body); err != nil {
			return err
		}
		c.loops = c.loops[:len(c.loops)-1]
		c.setLabel(postLbl)
		if st.post != nil {
			if err := c.emitStmt(st.post); err != nil {
				return err
			}
		}
		c.emit2Label(0xE0, topLbl, "JMP "+topLbl)
		c.setLabel(endLbl)
		return nil
	}
	return fmt.Errorf("unsupported statement %T", s)
}

// emitBranchIfFalse jumps to target when cond evaluates to false (0).
func (c *compiler) emitBranchIfFalse(cond expr, target string) error {
	// Constant fold while(1) / if(0)
	if n, ok := cond.(numExpr); ok {
		if n.val == 0 {
			c.emit2Label(0xE0, target, "JMP "+target)
		}
		return nil
	}
	// Optimize common patterns: (a == b), (a != b), (!x)
	if u, ok := cond.(unaryExpr); ok && u.op == tokBang {
		// !x is false when x != 0 -> branch to target if x != 0
		return c.emitBranchIfTrue(u.x, target)
	}
	if b, ok := cond.(binaryExpr); ok {
		if b.op == tokEqEq {
			// (a == b) is false when (a ^ b) != 0
			if err := c.emitXorOrSingle(b.left, b.right); err != nil {
				return err
			}
			// Jump to target if R0 != 0 -> skip jump if R0 == 0
			skip := c.newLabel("eqok")
			c.emit2(0x63, 0x00, "LDI R3, 00H")
			c.emit1(0x8C, "SUB R0, R3")
			c.emit2Label(0xF0, skip, "BZC "+skip)
			c.emit2Label(0xE0, target, "JMP "+target)
			c.labels[skip] = len(c.code)
			return nil
		}
		if b.op == tokBangEq {
			// (a != b) is false when (a ^ b) == 0 -> BZC target
			if err := c.emitXorOrSingle(b.left, b.right); err != nil {
				return err
			}
			savedR0 := c.r0Var
			c.emit2(0x63, 0x00, "LDI R3, 00H")
			c.emit1(0x8C, "SUB R0, R3")
			c.emit2Label(0xF0, target, "BZC "+target)
			c.r0Var = savedR0
			return nil
		}
	}
	// General expression: false when R0 == 0
	if err := c.emitExprToR0(cond); err != nil {
		return err
	}
	c.emit2(0x63, 0x00, "LDI R3, 00H")
	c.emit1(0x8C, "SUB R0, R3")
	c.emit2Label(0xF0, target, "BZC "+target)
	return nil
}

func (c *compiler) emitBranchIfTrue(cond expr, target string) error {
	if err := c.emitExprToR0(cond); err != nil {
		return err
	}
	skip := c.newLabel("skip")
	c.emit2(0x63, 0x00, "LDI R3, 00H")
	c.emit1(0x8C, "SUB R0, R3")
	c.emit2Label(0xF0, skip, "BZC "+skip)
	c.emit2Label(0xE0, target, "JMP "+target)
	c.labels[skip] = len(c.code)
	return nil
}

func (c *compiler) emitXorOrSingle(left, right expr) error {
	if n, ok := right.(numExpr); ok && n.val == 0 {
		return c.emitExprToR0(left)
	}
	if n, ok := left.(numExpr); ok && n.val == 0 {
		return c.emitExprToR0(right)
	}
	return c.emitBinary(tokCaret, left, right)
}

// isSimpleLeaf reports if e can be loaded straight into R1 without clobbering R0.
func (c *compiler) isSimpleLeaf(e expr) bool {
	switch e.(type) {
	case numExpr, identExpr:
		return true
	default:
		return false
	}
}

func (c *compiler) emitLeafToR1(e expr) error {
	switch x := e.(type) {
	case numExpr:
		c.emit2(0x61, x.val, fmt.Sprintf("LDI R1, %02XH", x.val))
		return nil
	case identExpr:
		vname := c.scopedVar(x.name)
		if vname == "" {
			return fmt.Errorf("line %d: undefined variable %q", x.line, x.name)
		}
		c.emit2Label(0xC1, "var_"+vname, "LAD R1, "+x.name)
		return nil
	default:
		return fmt.Errorf("internal: non-leaf %T", e)
	}
}

func (c *compiler) emitExprToR0(e expr) error {
	switch x := e.(type) {
	case numExpr:
		c.emit2(0x60, x.val, fmt.Sprintf("LDI R0, %02XH", x.val))
		return nil
	case identExpr:
		vname := c.scopedVar(x.name)
		if vname == "" {
			return fmt.Errorf("line %d: undefined variable %q", x.line, x.name)
		}
		c.emitLoadR0(vname, x.name)
		return nil
	case indexExpr:
		if _, ok := c.tableData[x.arr]; !ok {
			return fmt.Errorf("line %d: undefined const table %q", x.line, x.arr)
		}
		// Load index into R2 (RI), then LAD IDX R0, tbl_base
		switch idx := x.idx.(type) {
		case numExpr:
			c.emit2(0x62, idx.val, fmt.Sprintf("LDI R2, %02XH", idx.val))
			c.r2Var = ""
		case identExpr:
			vname := c.scopedVar(idx.name)
			if vname == "" {
				return fmt.Errorf("line %d: undefined index variable %q", idx.line, idx.name)
			}
			if c.r2Var != vname {
				c.emit2Label(0xC2, "var_"+vname, "LAD R2, "+idx.name)
				c.r2Var = vname
			}
		default:
			if err := c.emitExprToR0(x.idx); err != nil {
				return err
			}
			c.emit1(0x42, "MOV R2, R0")
			c.r2Var = ""
		}
		c.emit2Label(0xC8, "tbl_"+x.arr, "LAD IDX R0, "+x.arr)
		return nil
	case callExpr:
		switch x.name {
		case "io_in":
			if len(x.args) != 1 {
				return fmt.Errorf("line %d: io_in(port) expects 1 arg", x.line)
			}
			port, ok := x.args[0].(numExpr)
			if !ok {
				return fmt.Errorf("line %d: io_in port must be constant", x.line)
			}
			c.emit2(0x20, port.val, fmt.Sprintf("IN R0, %02XH", port.val))
			return nil
		case "ror8":
			if len(x.args) != 2 {
				return fmt.Errorf("line %d: ror8(val, count) expects 2 args", x.line)
			}
			if err := c.emitExprToR0(x.args[0]); err != nil {
				return err
			}
			switch cnt := x.args[1].(type) {
			case numExpr:
				c.emit2(0x63, cnt.val&7, fmt.Sprintf("LDI R3, %02XH", cnt.val&7))
			case identExpr:
				vname := c.scopedVar(cnt.name)
				if vname == "" {
					return fmt.Errorf("line %d: undefined var %q", cnt.line, cnt.name)
				}
				c.emit2Label(0xC3, "var_"+vname, "LAD R3, "+cnt.name)
			default:
				return fmt.Errorf("line %d: ror8 count must be constant or variable", x.line)
			}
			c.emit1(0xAC, "RR R0, R3")
			return nil
		default:
			return fmt.Errorf("line %d: unknown expression function %q", x.line, x.name)
		}
	case unaryExpr:
		switch x.op {
		case tokTilde:
			if err := c.emitExprToR0(x.x); err != nil {
				return err
			}
			c.emit1(0x41, "MOV R1, R0")
			c.emit2(0x60, 0xFF, "LDI R0, FFH")
			c.emit1(0x84, "SUB R0, R1 (~x)")
			return nil
		case tokMinus:
			if err := c.emitExprToR0(x.x); err != nil {
				return err
			}
			c.emit1(0x41, "MOV R1, R0")
			c.emit2(0x60, 0x00, "LDI R0, 00H")
			c.emit1(0x84, "SUB R0, R1 (-x)")
			return nil
		default:
			return fmt.Errorf("line %d: unsupported unary op %v", x.line, x.op)
		}
	case binaryExpr:
		return c.emitBinary(x.op, x.left, x.right)
	}
	return fmt.Errorf("unsupported expression %T", e)
}

func (c *compiler) emitBinary(op tokKind, left, right expr) error {
	// Peephole: v ^ ror8(v, k) entirely in registers R0/R1/R3 without spilling!
	if op == tokCaret {
		if lv, ok := left.(identExpr); ok {
			if rc, ok := right.(callExpr); ok && rc.name == "ror8" && len(rc.args) == 2 {
				if rv, ok := rc.args[0].(identExpr); ok && rv.name == lv.name {
					if cnt, ok := rc.args[1].(numExpr); ok {
						vname := c.scopedVar(lv.name)
						if vname == "" {
							return fmt.Errorf("line %d: undefined variable %q", lv.line, lv.name)
						}
						c.emitLoadR0(vname, lv.name)
						c.emit1(0x41, "MOV R1, R0")
						c.emit2(0x63, cnt.val&7, fmt.Sprintf("LDI R3, %02XH", cnt.val&7))
						c.emit1(0xAD, "RR R1, R3")
						c.emit1(0x43, "MOV R3, R0")
						c.emit1(0x94, "OR R0, R1")
						c.emit1(0x17, "AND R3, R1")
						c.emit1(0x8C, "SUB R0, R3 (XOR)")
						return nil
					}
				}
			}
		}
	}

	// Special-case x << 1 -> ADD R0, R0
	if op == tokShl {
		cnt, ok := right.(numExpr)
		if !ok {
			return fmt.Errorf("shift count must be a constant")
		}
		if err := c.emitExprToR0(left); err != nil {
			return err
		}
		for i := byte(0); i < cnt.val; i++ {
			c.emit1(0x00, "ADD R0, R0 (<<1)")
		}
		return nil
	}

	// For commutative ops, if right is already cached in R0 and left is a leaf, swap!
	if (op == tokPlus || op == tokAmp || op == tokPipe || op == tokCaret) && c.isSimpleLeaf(left) {
		if rv, ok := right.(identExpr); ok && c.scopedVar(rv.name) == c.r0Var && c.r0Var != "" {
			left, right = right, left
		}
	}

	// Spill-free evaluation when either operand is a simple leaf!
	if c.isSimpleLeaf(right) {
		if err := c.emitExprToR0(left); err != nil {
			return err
		}
		if err := c.emitLeafToR1(right); err != nil {
			return err
		}
	} else if c.isSimpleLeaf(left) {
		// Evaluate complex RHS first into R0, move to R1, then load simple LHS into R0!
		if err := c.emitExprToR0(right); err != nil {
			return err
		}
		c.emit1(0x41, "MOV R1, R0")
		if err := c.emitExprToR0(left); err != nil {
			return err
		}
	} else {
		c.usedT0 = true
		if err := c.emitExprToR0(left); err != nil {
			return err
		}
		c.emit2Label(0xD0, "var___T0", "STA __T0")
		if err := c.emitExprToR0(right); err != nil {
			return err
		}
		c.emit1(0x41, "MOV R1, R0")
		c.emit2Label(0xC0, "var___T0", "LAD R0, __T0")
	}

	switch op {
	case tokPlus:
		c.emit1(0x04, "ADD R0, R1")
	case tokMinus:
		c.emit1(0x84, "SUB R0, R1")
	case tokAmp:
		c.emit1(0x14, "AND R0, R1")
	case tokPipe:
		c.emit1(0x94, "OR R0, R1")
	case tokCaret:
		// R0 = (R0 | R1) - (R0 & R1)
		c.emit1(0x43, "MOV R3, R0")
		c.emit1(0x94, "OR R0, R1")
		c.emit1(0x17, "AND R3, R1")
		c.emit1(0x8C, "SUB R0, R3 (XOR)")
	default:
		return fmt.Errorf("unsupported binary op %v", op)
	}
	return nil
}

func (c *compiler) formatOutput(img *CompiledImage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "; // Compiled by OpenCMA (Code: %dB, Tables: %dB, Vars: %dB, Free: %dB) //\n",
		img.CodeSize, img.TableSize, img.VarSize, img.FreeBytes)
	// Document variable map
	var varPairs []string
	for name, addr := range img.Vars {
		varPairs = append(varPairs, fmt.Sprintf("%s=%02XH", name, addr))
	}
	sort.Strings(varPairs)
	fmt.Fprintf(&b, "; // Vars: %s //\n", strings.Join(varPairs, ", "))
	b.WriteString("; //****** Start Of Main Memory Data ******//\n")
	for addr, val := range img.Code {
		if cmt, ok := c.comments[addr]; ok {
			fmt.Fprintf(&b, "$P %02X %02X    ; %s\n", addr, val, cmt)
		} else {
			fmt.Fprintf(&b, "$P %02X %02X\n", addr, val)
		}
	}
	// Tables in address order
	var tblAddrs []int
	for a := range img.TableBytes {
		tblAddrs = append(tblAddrs, int(a))
	}
	sort.Ints(tblAddrs)
	for _, a := range tblAddrs {
		fmt.Fprintf(&b, "$P %02X %02X    ; table\n", a, img.TableBytes[byte(a)])
	}
	// Initialized variables
	var initAddrs []int
	for a := range img.VarInits {
		initAddrs = append(initAddrs, int(a))
	}
	sort.Ints(initAddrs)
	for _, a := range initAddrs {
		fmt.Fprintf(&b, "$P %02X %02X    ; init var\n", a, img.VarInits[byte(a)])
	}
	b.WriteString("; //***** End Of Main Memory Data *****//\n")
	b.WriteString("; //** Start Of MicroController Data **//\n")
	for _, m := range standardMicrocode(img.ExtMicro) {
		fmt.Fprintf(&b, "$M %02X %06X    ; %s\n", m.addr, m.code, m.desc)
	}
	b.WriteString("; //** End Of MicroController Data **//\n")
	return b.String()
}

type microEntry struct {
	addr byte
	code uint32
	desc string
}

func standardMicrocode(extMicro bool) []microEntry {
	entries := []microEntry{
		{0x00, 0x000001, "NOP"},
		{0x01, 0x006D43, "PC->AR, PC+1"},
		{0x03, 0x107070, "MEM->IR, P<1>"},
		{0x04, 0x002405, "RS->B"},
		{0x05, 0x04B201, "A+B->RD"},
		{0x06, 0x002407, "RS->B"},
		{0x07, 0x013201, "A&B->RD"},
		{0x08, 0x106009, "MEM->AR"},
		{0x09, 0x183001, "IO->RD"},
		{0x0A, 0x106010, "MEM->AR"},
		{0x0B, 0x000001, "NOP"},
		{0x0C, 0x103001, "MEM->RD"},
		{0x0D, 0x200601, "RD->MEM"},
		{0x0E, 0x005341, "A->PC"},
		{0x0F, 0x0000CB, "NOP, P<3>"},
		{0x10, 0x280401, "RS->IO"},
		{0x11, 0x103001, "MEM->RD"},
		{0x12, 0x06B201, "A+1->RD"},
		{0x13, 0x002414, "RS->B"},
		{0x14, 0x05B201, "A-B->RD"},
		{0x15, 0x002416, "RS->B"},
		{0x16, 0x01B201, "A|B->RD"},
		{0x17, 0x002418, "RS->B"},
		{0x18, 0x02B201, "ROR(A,B)->RD"},
		{0x1B, 0x005341, "A->PC"},
		{0x1C, 0x10101D, "MEM->A"},
		{0x1D, 0x10608C, "MEM->AR, P<2>"},
		{0x1E, 0x10601F, "MEM->AR"},
		{0x1F, 0x101020, "MEM->A"},
		{0x20, 0x10608C, "MEM->AR, P<2>"},
		{0x28, 0x101029, "MEM->A"},
		{0x29, 0x00282A, "RI->B"},
		{0x2A, 0x04E22B, "A+B->AR"},
		{0x2B, 0x04928C, "A+B->A, P<2>"},
		{0x2C, 0x10102D, "MEM->A"},
		{0x2D, 0x002C2E, "PC->B"},
		{0x2E, 0x04E22F, "A+B->AR"},
		{0x2F, 0x04928C, "A+B->A, P<2>"},
		{0x30, 0x001604, "RD->A"},
		{0x31, 0x001606, "RD->A"},
		{0x32, 0x006D48, "PC->AR, PC+1"},
		{0x33, 0x006D4A, "PC->AR, PC+1"},
		{0x34, 0x003401, "RS->RD"},
		{0x35, 0x000035, "HLT"},
		{0x36, 0x006D51, "PC->AR, PC+1"},
		{0x37, 0x001612, "RD->A"},
		{0x38, 0x001613, "RD->A"},
		{0x39, 0x001615, "RD->A"},
		{0x3A, 0x001617, "RD->A"},
		{0x3B, 0x000001, "NOP"},
		{0x3C, 0x006D5C, "PC->AR, PC+1"},
		{0x3D, 0x006D5E, "PC->AR, PC+1"},
		{0x3E, 0x006D68, "PC->AR, PC+1"},
		{0x3F, 0x006D6C, "PC->AR, PC+1"},
	}
	if extMicro {
		// Extend unused opcode 0xB (uAddr 3B) to DEC RD using ALU S3..S0=1100 (A-1->RD)
		entries = append(entries, microEntry{0x19, 0x063201, "A-1->RD (ext DEC)"})
		for i := range entries {
			if entries[i].addr == 0x3B {
				entries[i] = microEntry{0x3B, 0x001619, "RD->A (ext DEC)"}
			}
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].addr < entries[j].addr })
	}
	return entries
}
