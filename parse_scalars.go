package jsonmend

import "unicode/utf8"

func isTokenEnd(src []byte, pos int) bool {
	if pos >= len(src) {
		return true
	}
	b := src[pos]
	if b < 0x80 {
		return charFlags[b]&(flagDelimiter|flagWhitespace) != 0
	}
	return specialWhitespaceSize(src, pos) > 0
}

func (p *parser) parseNumber() bool {
	n := len(p.src)
	start := p.i
	hasMinus := false
	invalid := false

	if p.src[p.i] == '-' {
		hasMinus = true
		p.i++
		if isTokenEnd(p.src, p.i) {
			p.flushHeldWS()
			p.dst = append(p.dst, '-', '0')
			return true
		}
	}

	intStart := p.i
	for p.i < n && isDigitByte(p.src[p.i]) {
		p.i++
	}
	intLen := p.i - intStart
	if intLen > 1 && p.src[intStart] == '0' {
		invalid = true
	}

	needLeadingZero := false
	needFracZero := false
	dotPos := -1
	if p.i < n && p.src[p.i] == '.' {
		dotPos = p.i
		if intLen == 0 {
			needLeadingZero = true
		}
		p.i++
		fracStart := p.i
		for p.i < n && isDigitByte(p.src[p.i]) {
			p.i++
		}
		if p.i == fracStart {
			needFracZero = true
		}
	}

	needExpZero := false
	if p.i > start && p.i < n && (p.src[p.i] == 'e' || p.src[p.i] == 'E') {
		if intLen == 0 && dotPos == -1 {
			invalid = true
		}
		p.i++
		if p.i < n && (p.src[p.i] == '-' || p.src[p.i] == '+') {
			p.i++
		}
		expDigitStart := p.i
		for p.i < n && isDigitByte(p.src[p.i]) {
			p.i++
		}
		if p.i == expDigitStart {
			needExpZero = true
		}
	}

	if !isTokenEnd(p.src, p.i) {
		p.i = start
		return false
	}

	p.flushHeldWS()
	if invalid {
		p.dst = append(p.dst, '"')
		p.dst = append(p.dst, p.src[start:p.i]...)
		p.dst = append(p.dst, '"')
		return true
	}
	if !needLeadingZero && !needFracZero && !needExpZero {
		p.dst = append(p.dst, p.src[start:p.i]...)
		return true
	}

	cur := start
	if hasMinus {
		p.dst = append(p.dst, '-')
		cur++
	}
	if needLeadingZero {
		p.dst = append(p.dst, '0')
	}
	if needFracZero {
		p.dst = append(p.dst, p.src[cur:dotPos+1]...)
		p.dst = append(p.dst, '0')
		cur = dotPos + 1
	}
	p.dst = append(p.dst, p.src[cur:p.i]...)
	if needExpZero {
		p.dst = append(p.dst, '0')
	}
	return true
}

func (p *parser) parseKeywords() bool {
	switch p.src[p.i] {
	case 't':
		return p.parseKeyword("true", "true")
	case 'f':
		return p.parseKeyword("false", "false")
	case 'n':
		return p.parseKeyword("null", "null")
	case 'T':
		return p.parseKeyword("True", "true")
	case 'F':
		return p.parseKeyword("False", "false")
	case 'N':
		return p.parseKeyword("None", "null")
	default:
		return false
	}
}

func (p *parser) parseKeyword(name, value string) bool {
	end := p.i + len(name)
	if end > len(p.src) {
		return false
	}
	if string(p.src[p.i:end]) != name {
		return false
	}
	if !isTokenEnd(p.src, end) {
		return false
	}
	p.flushHeldWS()
	p.dst = append(p.dst, value...)
	p.i = end
	return true
}

func (p *parser) parseUnquotedString(isKey bool, depth int) (bool, error) {
	n := len(p.src)
	start := p.i
	if start >= n {
		return false, nil
	}

	// Single-pass fast path for safe ASCII unquoted object keys (e.g. user_id: 123).
	if isKey && unquotedKeySafe[p.src[start]] != 0 {
		j := start + 1
		for j < n && unquotedKeySafe[p.src[j]] != 0 {
			j++
		}
		if j < n && p.src[j] == ':' {
			p.flushHeldWS()
			p.dst = append(p.dst, '"')
			p.dst = append(p.dst, p.src[start:j]...)
			p.dst = append(p.dst, '"')
			p.i = j
			return true, nil
		}
	}

	if !isKey && isFuncNameStartByte(p.src[p.i]) {
		for p.i < n && isFuncNameByte(p.src[p.i]) {
			p.i++
		}
		j := p.i
		for j < n {
			if isWhitespaceByte(p.src[j]) {
				j++
				continue
			}
			if sz := specialWhitespaceSize(p.src, j); sz > 0 {
				j += sz
				continue
			}
			break
		}
		if j < n && p.src[j] == '(' {
			childDepth, err := p.nextNestingDepth(depth, j)
			if err != nil {
				return false, err
			}
			p.i = j + 1
			processed, err := p.parseValue(childDepth)
			if err != nil {
				return false, err
			}
			if !processed {
				p.flushHeldWS()
				p.dst = append(p.dst, "null"...)
			}
			if p.i < n && p.src[p.i] == ')' {
				p.i++
				if p.i < n && p.src[p.i] == ';' {
					p.i++
				}
			}
			return true, nil
		}
	}

	if !isKey && hasURLPrefix(p.src[start:]) {
		allowDataComma := hasPrefixFold(p.src[start:], "data://")
		for p.i < n {
			if isURLCharByte(p.src[p.i]) {
				p.i++
				continue
			}
			if allowDataComma && p.src[p.i] == ',' && p.i+1 < n && isURLCharByte(p.src[p.i+1]) {
				allowDataComma = false
				p.i++
				continue
			}
			break
		}
	} else {
		for p.i < n {
			b := p.src[p.i]
			if b < 0x80 {
				if isUnquotedDelimiterByte(b) {
					break
				}
				if extraFlags[b]&flagASCIIQuote != 0 {
					if !isKey && b == '"' && p.i > start {
						k := p.i + 1
						for k < n && p.src[k] != '"' && p.src[k] != ':' && !isUnquotedDelimiterByte(p.src[k]) {
							k++
						}
						if k < n && p.src[k] == '"' {
							p.i = k + 1
							continue
						}
					}
					break
				}
				if isKey && b == ':' {
					break
				}
				p.i++
			} else {
				if _, sz := decodeUTF8QuoteAt(p.src, p.i); sz > 0 {
					break
				}
				_, sz := utf8.DecodeRune(p.src[p.i:])
				p.i += sz
			}
		}
	}

	if p.i <= start {
		return false, nil
	}

	for p.i > start && isWhitespaceByte(p.src[p.i-1]) {
		p.i--
	}

	symbol := p.src[start:p.i]
	if !isKey && len(symbol) == 9 && string(symbol) == "undefined" {
		p.flushHeldWS()
		p.dst = append(p.dst, "null"...)
	} else {
		if err := p.appendJSONQuoted(symbol, start); err != nil {
			return false, err
		}
	}

	if p.i < n && p.src[p.i] == '"' {
		p.i++
	}
	return true, nil
}

func (p *parser) parseRegex() error {
	n := len(p.src)
	start := p.i
	p.i++
	inCharClass := false
	escaped := false
	closed := false

	for p.i < n && !closed {
		b := p.src[p.i]
		switch {
		case escaped:
			escaped = false
		case b == '\\':
			escaped = true
		case b == '[':
			inCharClass = true
		case b == ']':
			inCharClass = false
		case b == '/' && !inCharClass:
			closed = true
		}
		p.i++
	}

	for p.i < n && isRegexFlagByte(p.src[p.i]) {
		p.i++
	}

	return p.appendJSONQuoted(p.src[start:p.i], start)
}

func (p *parser) appendJSONQuoted(s []byte, srcOffset int) error {
	p.flushHeldWS()
	oBefore := len(p.dst)
	dst := p.dst
	dst = append(dst, '"')
	n := len(s)
	i := 0
	for i < n {
		spanStart := i
		i = scanSafeDoubleASCII(s, i)
		if i > spanStart {
			dst = append(dst, s[spanStart:i]...)
		}
		if i >= n {
			break
		}
		b := s[i]
		switch b {
		case '"':
			dst = append(dst, '\\', '"')
			i++
		case '\\':
			dst = append(dst, '\\', '\\')
			i++
		case '\b':
			dst = append(dst, '\\', 'b')
			i++
		case '\f':
			dst = append(dst, '\\', 'f')
			i++
		case '\n':
			dst = append(dst, '\\', 'n')
			i++
		case '\r':
			dst = append(dst, '\\', 'r')
			i++
		case '\t':
			dst = append(dst, '\\', 't')
			i++
		default:
			if b < 0x20 {
				if p.escapeControlChars {
					dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
					i++
				} else {
					p.dst = p.dst[:oBefore]
					return invalidControlCharError(b, srcOffset+i)
				}
			} else {
				r, size := utf8.DecodeRune(s[i:])
				if r == utf8.RuneError && size == 1 {
					dst = append(dst, 0xef, 0xbf, 0xbd)
					i++
				} else {
					dst = append(dst, s[i:i+size]...)
					i += size
				}
			}
		}
	}
	dst = append(dst, '"')
	p.dst = dst
	return nil
}
