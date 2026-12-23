package cc

import (
	"fmt"
	"strconv"
	"unicode"
)

type tokKind int

const (
	tokEOF tokKind = iota
	tokIdent
	tokNum
	// Keywords
	tokUint8
	tokConst
	tokVoid
	tokIf
	tokElse
	tokWhile
	tokFor
	tokReturn
	tokBreak
	tokContinue
	// Punctuation & operators
	tokLParen
	tokRParen
	tokLBrace
	tokRBrace
	tokLBrack
	tokRBrack
	tokSemi
	tokComma
	tokAssign
	tokPlus
	tokMinus
	tokAmp
	tokPipe
	tokCaret
	tokTilde
	tokBang
	tokPlusPlus
	tokMinusMinus
	tokPlusEq
	tokMinusEq
	tokAmpEq
	tokPipeEq
	tokCaretEq
	tokEqEq
	tokBangEq
	tokShl
)

type token struct {
	kind tokKind
	text string
	num  uint8
	line int
}

var keywords = map[string]tokKind{
	"uint8_t":  tokUint8,
	"const":    tokConst,
	"void":     tokVoid,
	"if":       tokIf,
	"else":     tokElse,
	"while":    tokWhile,
	"for":      tokFor,
	"return":   tokReturn,
	"break":    tokBreak,
	"continue": tokContinue,
}

func lex(src string) ([]token, error) {
	var out []token
	line := 1
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == '\n' {
			line++
			i++
			continue
		}
		if unicode.IsSpace(rune(c)) {
			i++
			continue
		}
		// Line comment //
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment /* ... */
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 >= n {
				return nil, fmt.Errorf("line %d: unterminated block comment", line)
			}
			i += 2
			continue
		}
		// Identifier or keyword
		if unicode.IsLetter(rune(c)) || c == '_' {
			start := i
			for i < n && (unicode.IsLetter(rune(src[i])) || unicode.IsDigit(rune(src[i])) || src[i] == '_') {
				i++
			}
			word := src[start:i]
			if kw, ok := keywords[word]; ok {
				out = append(out, token{kind: kw, text: word, line: line})
			} else {
				out = append(out, token{kind: tokIdent, text: word, line: line})
			}
			continue
		}
		// Number (decimal or 0x hex)
		if unicode.IsDigit(rune(c)) {
			start := i
			if c == '0' && i+1 < n && (src[i+1] == 'x' || src[i+1] == 'X') {
				i += 2
				for i < n && (unicode.IsDigit(rune(src[i])) || (src[i] >= 'a' && src[i] <= 'f') || (src[i] >= 'A' && src[i] <= 'F')) {
					i++
				}
			} else {
				for i < n && unicode.IsDigit(rune(src[i])) {
					i++
				}
			}
			lit := src[start:i]
			v, err := strconv.ParseUint(lit, 0, 8)
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid uint8 literal %q: %w", line, lit, err)
			}
			out = append(out, token{kind: tokNum, text: lit, num: uint8(v), line: line})
			continue
		}
		// Two-char operators
		if i+1 < n {
			two := src[i : i+2]
			var k tokKind
			switch two {
			case "++":
				k = tokPlusPlus
			case "--":
				k = tokMinusMinus
			case "+=":
				k = tokPlusEq
			case "-=":
				k = tokMinusEq
			case "&=":
				k = tokAmpEq
			case "|=":
				k = tokPipeEq
			case "^=":
				k = tokCaretEq
			case "==":
				k = tokEqEq
			case "!=":
				k = tokBangEq
			case "<<":
				k = tokShl
			}
			if k != 0 {
				out = append(out, token{kind: k, text: two, line: line})
				i += 2
				continue
			}
		}
		// Single-char operators/punctuation
		var k tokKind
		switch c {
		case '(':
			k = tokLParen
		case ')':
			k = tokRParen
		case '{':
			k = tokLBrace
		case '}':
			k = tokRBrace
		case '[':
			k = tokLBrack
		case ']':
			k = tokRBrack
		case ';':
			k = tokSemi
		case ',':
			k = tokComma
		case '=':
			k = tokAssign
		case '+':
			k = tokPlus
		case '-':
			k = tokMinus
		case '&':
			k = tokAmp
		case '|':
			k = tokPipe
		case '^':
			k = tokCaret
		case '~':
			k = tokTilde
		case '!':
			k = tokBang
		default:
			return nil, fmt.Errorf("line %d: unexpected character %q", line, c)
		}
		out = append(out, token{kind: k, text: string(c), line: line})
		i++
	}
	out = append(out, token{kind: tokEOF, line: line})
	return out, nil
}
