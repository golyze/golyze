package check

// blankBodiesBytes is blankBodiesScanner reading the bytes itself: it was
// 2.7% of golyze's CPU time, most of it in go/scanner and the token.File it
// made again after each body. It follows the scanner only as far as
// BlankBodies looks: brackets, semicolons (inserted ones included), and the
// keywords func, struct and interface; other tokens may be read merged, as
// they change nothing it looks at. It returns false for what it does not
// read the scanner's way (a byte that is not ASCII outside strings and
// comments, a literal or comment not terminated, a character Go does not
// use), and the caller falls back to the scanner. What it changes goes to buf,
// or to a new slice when buf is too small.
func blankBodiesBytes(src, buf []byte) ([]byte, bool) {
	var out []byte
	start := 0
	for start < len(src) {
		next, ok := findBody(src, start)
		if !ok {
			return nil, false
		}
		if next < 0 {
			break
		}
		end := skipBody(src, next)
		if end < 0 {
			return src, true
		}
		if returnsAddress(src[next:end]) {
			start = end + 1
			continue
		}
		if out == nil {
			out = append(buf[:0], src...)
		}
		for i := next; i < end; i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
		start = end + 1
	}
	if out == nil {
		return src, true
	}
	return out, true
}

type skimToken uint8

const (
	skimStart skimToken = iota // no token yet, as token.ILLEGAL in the scanner's loop
	skimOther
	skimFunc
	skimStruct
	skimInterface
	skimLParen
	skimLBrack
	skimRParen
	skimRBrack
	skimLBrace
	skimRBrace
	skimSemicolon
)

// findBody returns the offset just past the brace that opens the first
// top-level function body from start on, or -1, reading as BlankBodies'
// scanner loop does from a fresh scanner at start.
func findBody(src []byte, start int) (int, bool) {
	depth := 0
	inFunc := false
	prev := skimStart
	insertSemi := false
	i := start
	n := len(src)
	// handle mirrors the scanner loop's switch; it returns the body's
	// offset once one opens.
	handle := func(tok skimToken, at int) int {
		switch tok {
		case skimFunc:
			if depth == 0 && (prev == skimSemicolon || prev == skimStart) {
				inFunc = true
			}
		case skimLParen, skimLBrack:
			depth++
		case skimRParen, skimRBrack, skimRBrace:
			depth--
		case skimLBrace:
			if inFunc && depth == 0 && prev != skimStruct && prev != skimInterface {
				return at + 1
			}
			depth++
		case skimSemicolon:
			if depth == 0 {
				inFunc = false
			}
		}
		prev = tok
		return -1
	}
	for {
		// Spaces and comments; a newline among them, or the end, ends a
		// line where the scanner may insert a semicolon.
		newline := false
		for i < n {
			c := src[i]
			if c == ' ' || c == '\t' || c == '\r' {
				i++
				continue
			}
			if c == '\n' {
				newline = true
				i++
				continue
			}
			if c == '/' && i+1 < n && src[i+1] == '/' {
				newline = true
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			if c == '/' && i+1 < n && src[i+1] == '*' {
				j := i + 2
				for {
					if j+1 >= n {
						return 0, false
					}
					if src[j] == '*' && src[j+1] == '/' {
						break
					}
					if src[j] == '\n' {
						newline = true
					}
					j++
				}
				i = j + 2
				continue
			}
			break
		}
		if insertSemi && (newline || i >= n) {
			if next := handle(skimSemicolon, i); next >= 0 {
				return next, true
			}
		}
		if i >= n {
			return -1, true
		}
		at := i
		c := src[i]
		tok := skimOther
		switch {
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			for i < n && isIdentByte(src[i]) {
				if src[i] >= 0x80 {
					return 0, false
				}
				i++
			}
			switch string(src[at:i]) {
			case "func":
				tok, insertSemi = skimFunc, false
			case "struct":
				tok, insertSemi = skimStruct, false
			case "interface":
				tok, insertSemi = skimInterface, false
			case "break", "continue", "fallthrough", "return":
				insertSemi = true
			case "case", "chan", "const", "default", "defer", "else", "for", "go", "goto", "if",
				"import", "map", "package", "range", "select", "switch", "type", "var":
				insertSemi = false
			default:
				insertSemi = true
			}
		case c >= '0' && c <= '9' || c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9':
			// Number literals, read greedily: a token merged into one is
			// another number, identifier or operator, none of which
			// BlankBodies looks at.
			for i < n {
				d := src[i]
				if d == '_' || d == '.' || d >= '0' && d <= '9' || d >= 'a' && d <= 'z' || d >= 'A' && d <= 'Z' {
					i++
					if (d == 'e' || d == 'E' || d == 'p' || d == 'P') && i < n && (src[i] == '+' || src[i] == '-') {
						i++
					}
					continue
				}
				if d >= 0x80 {
					return 0, false
				}
				break
			}
			insertSemi = true
		case c == '"' || c == '\'':
			i++
			for {
				if i >= n || src[i] == '\n' {
					return 0, false
				}
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == c {
					i++
					break
				}
				i++
			}
			insertSemi = true
		case c == '`':
			i++
			for {
				if i >= n {
					return 0, false
				}
				if src[i] == '`' {
					i++
					break
				}
				i++
			}
			insertSemi = true
		default:
			i++
			insertSemi = false
			switch c {
			case '(':
				tok = skimLParen
			case '[':
				tok = skimLBrack
			case ')':
				tok, insertSemi = skimRParen, true
			case ']':
				tok, insertSemi = skimRBrack, true
			case '{':
				tok = skimLBrace
			case '}':
				tok, insertSemi = skimRBrace, true
			case ';':
				tok = skimSemicolon
			case '+', '-':
				if i < n && src[i] == c {
					i++
					insertSemi = true
				}
			case '*', '/', '%', '&', '|', '^', '<', '>', '=', '!', ':', ',', '.', '~':
			default:
				return 0, false
			}
		}
		if next := handle(tok, at); next >= 0 {
			return next, true
		}
	}
}
