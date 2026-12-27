package check

import (
	"bytes"
	"go/scanner"
	"go/token"
)

// BlankBodies returns src with the contents of every top-level function
// body replaced by spaces, newlines kept, so positions are unchanged. A
// package whose bodies are never type-checked parses far less this way:
// the parser still reads the blanks, but builds no statements for them.
// Only function declarations are blanked: a function type can also open a
// composite literal (`[...]func(){f, g}`), whose elements set its type.
// A body that starts with `return &` is kept, so the driver can still tell
// new-like functions (`return &x`) that make it check the bodies after all.
// src is not modified.
func BlankBodies(src []byte) []byte { return blankBodies(src, nil) }

// blankBodies is BlankBodies that writes to buf when it is large enough.
func blankBodies(src, buf []byte) []byte {
	if out, ok := blankBodiesBytes(src, buf); ok {
		return out
	}
	return blankBodiesScanner(src)
}

// blankBodiesScanner is BlankBodies with go/scanner, for the files
// blankBodiesBytes leaves to it.
func blankBodiesScanner(src []byte) []byte {
	var out []byte
	var s scanner.Scanner
	fset := token.NewFileSet()
	start := 0
	for start < len(src) {
		f := fset.AddFile("", -1, len(src)-start)
		s.Init(f, src[start:], nil, 0)
		next := -1
		depth := 0 // of (), [] and {} outside function bodies
		inFunc := false
		var prev token.Token
		for {
			pos, tok, _ := s.Scan()
			if tok == token.EOF {
				break
			}
			switch tok {
			case token.FUNC:
				// A declaration starts the file or follows a semicolon.
				if depth == 0 && (prev == token.SEMICOLON || prev == token.ILLEGAL) {
					inFunc = true
				}
			case token.LPAREN, token.LBRACK:
				depth++
			case token.RPAREN, token.RBRACK, token.RBRACE:
				depth--
			case token.LBRACE:
				if inFunc && depth == 0 && prev != token.STRUCT && prev != token.INTERFACE {
					next = start + f.Offset(pos) + 1
				} else {
					depth++
				}
			case token.SEMICOLON:
				if depth == 0 {
					inFunc = false
				}
			}
			if next >= 0 {
				break
			}
			prev = tok
		}
		if next < 0 {
			break
		}
		end := skipBody(src, next)
		if end < 0 {
			return src // unbalanced: let the parser report it
		}
		if returnsAddress(src[next:end]) {
			start = end + 1
			continue
		}
		if out == nil {
			out = make([]byte, len(src))
			copy(out, src)
		}
		for i := next; i < end; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
		start = end + 1
	}
	if out == nil {
		return src
	}
	return out
}

// skipBody returns the offset of the brace that closes the body opened just
// before i, or -1. It knows only what can hide a brace: comments, strings
// and rune literals.
func skipBody(src []byte, i int) int {
	depth := 1
	for i < len(src) {
		switch c := src[i]; c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				for i < len(src) && src[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < len(src) && src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
					i++
				}
				i += 2
				continue
			}
		case '"', '\'':
			i++
			for i < len(src) && src[i] != c && src[i] != '\n' {
				if src[i] == '\\' {
					i++
				}
				i++
			}
		case '`':
			i++
			for i < len(src) && src[i] != '`' {
				i++
			}
		}
		i++
	}
	return -1
}

// returnsAddress reports whether a body's first statement, past spaces and
// comments, starts with `return &`.
func returnsAddress(body []byte) bool {
	for len(body) > 0 {
		switch {
		case body[0] == ' ' || body[0] == '\t' || body[0] == '\n' || body[0] == '\r':
			body = body[1:]
		case bytes.HasPrefix(body, []byte("//")):
			i := bytes.IndexByte(body, '\n')
			if i < 0 {
				return false
			}
			body = body[i:]
		case bytes.HasPrefix(body, []byte("/*")):
			i := bytes.Index(body, []byte("*/"))
			if i < 0 {
				return false
			}
			body = body[i+2:]
		default:
			rest, ok := bytes.CutPrefix(body, []byte("return"))
			return ok && len(rest) > 0 && !isIdentByte(rest[0]) && bytes.HasPrefix(bytes.TrimLeft(rest, " \t"), []byte("&"))
		}
	}
	return false
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
