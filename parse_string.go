package jsonmend

import (
	"bytes"
	"fmt"
	"unicode/utf8"
)

func (p *parser) parseString(stopAtDelimiter bool, stopAtIndex int) (bool, error) {
	if !stopAtDelimiter && stopAtIndex == -1 && p.i < len(p.src) {
		switch p.src[p.i] {
		case '"':
			if p.parseDoubleStringFast() {
				return true, nil
			}
		case '\'':
			if p.parseSingleStringFast() {
				return true, nil
			}
		}
	}
	processed, canConcat, err := p.parseStringPart(stopAtDelimiter, stopAtIndex)
	if err != nil || !processed {
		return processed, err
	}
	if canConcat {
		if err := p.parseConcatenatedString(); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (p *parser) parseDoubleStringFast() bool {
	src := p.src
	n := len(src)
	start := p.i

	pos, kind := scanDoubleStringRepair(src, start)
	switch kind {
	case strClosed:
		i := pos - 1
		if pos >= n || src[pos] == ',' || src[pos] == ':' ||
			(src[pos] == '}' && bytes.IndexByte(src[start+1:i], '{') < 0) ||
			(src[pos] == ']' && bytes.IndexByte(src[start+1:i], '[') < 0) {
			p.flushHeldWS()
			p.dst = append(p.dst, src[start:pos]...)
			p.i = pos
			return true
		}
		return false
	case strTruncated:
		if pos != n {
			return false
		}
		iPrev := prevNonWhitespaceIndex(src, n-1)
		if iPrev != -1 {
			if prev := src[iPrev]; prev == '+' || prev == '}' || prev == ']' {
				return false
			}
		}
		p.flushHeldWS()
		p.dst = append(p.dst, src[start:n]...)
		p.insertBeforeLastWhitespace('"')
		p.i = n
		return true
	default:
		return false
	}
}

func (p *parser) parseSingleStringFast() bool {
	src := p.src
	n := len(src)
	start := p.i

	i := scanSingleStringFast(src, start)
	if i < 0 {
		return false
	}
	after := i + 1
	if after >= n || src[after] == ',' || src[after] == ':' ||
		(src[after] == '}' && bytes.IndexByte(src[start+1:i], '{') < 0) ||
		(src[after] == ']' && bytes.IndexByte(src[start+1:i], '[') < 0) {
		p.flushHeldWS()
		p.dst = append(p.dst, '"')
		p.dst = append(p.dst, src[start+1:i]...)
		p.dst = append(p.dst, '"')
		p.i = after
		return true
	}
	return false
}

func (p *parser) parseStringPart(stopAtDelimiter bool, stopAtIndex int) (bool, bool, error) {
	n := len(p.src)
	if p.i >= n {
		return false, false, nil
	}

	skipEscapeChars := false
	if p.src[p.i] == '\\' && p.i+1 < n && isQuoteAt(p.src, p.i+1) {
		skipEscapeChars = true
		p.i++
	}

	var (
		mode           quoteMode
		quoteSize      int
		openedByEntity bool
		openEntityChar byte
	)
	if !skipEscapeChars && p.src[p.i] == '&' {
		if r, eLen, ok := matchHTMLEntity(p.src, p.i); ok && (r == '"' || r == '\'') {
			openedByEntity = true
			openEntityChar = byte(r)
			quoteSize = eLen
			if openEntityChar == '\'' {
				mode = quoteSingle
			} else {
				mode = quoteDouble
			}
		}
	}
	if !openedByEntity {
		mode, quoteSize = decodeQuoteAt(p.src, p.i)
	}
	if quoteSize == 0 {
		return false, false, nil
	}

	p.flushHeldWS()
	iBefore := p.i
	oBefore := len(p.dst)

	p.dst = append(p.dst, '"')
	p.i += quoteSize

	safeMask := flagSafeDoubleStr
	switch mode {
	case quoteSingle:
		safeMask = flagSafeSingleStr
	case quoteSingleLike:
		safeMask = flagSafeSingleLikeStr
	}

	bracketScanned := oBefore + 1
	var parenDepth, squareDepth, curlyDepth int
	scanBracketsTo := func(limit int) {
		for bracketScanned < limit {
			switch p.dst[bracketScanned] {
			case '(':
				parenDepth++
			case ')':
				if parenDepth > 0 {
					parenDepth--
				}
			case '[':
				squareDepth++
			case ']':
				if squareDepth > 0 {
					squareDepth--
				}
			case '{':
				curlyDepth++
			case '}':
				if curlyDepth > 0 {
					curlyDepth--
				}
			}
			bracketScanned++
		}
	}

	for {
		if p.i >= n {
			iPrev := prevNonWhitespaceIndex(p.src, p.i-1)
			if !stopAtDelimiter && iPrev != -1 {
				prev := p.src[iPrev]
				if prev == '+' {
					p.i = iBefore
					p.dst = p.dst[:oBefore]
					return p.parseStringPart(false, iPrev)
				}
				if (prev == '}' || prev == ']') && hasUnmatchedCloser(p.src[iBefore+quoteSize:iPrev+1], prev) {
					p.i = iBefore
					p.dst = p.dst[:oBefore]
					return p.parseStringPart(true, -1)
				}
			}
			p.insertBeforeLastWhitespace('"')
			return true, false, nil
		}

		if stopAtIndex != -1 && p.i == stopAtIndex {
			p.insertBeforeLastWhitespace('"')
			return true, p.src[p.i] == '+', nil
		}

		if !stopAtDelimiter && stopAtIndex == -1 {
			spanStart := p.i
			if openedByEntity {
				for p.i < n && extraFlags[p.src[p.i]]&safeMask != 0 && p.src[p.i] != '&' {
					p.i++
				}
			} else {
				switch mode {
				case quoteDouble, quoteDoubleLike:
					p.i = scanSafeDoubleASCII(p.src, p.i)
				case quoteSingle:
					p.i = scanSafeSingleASCII(p.src, p.i)
				default:
					for p.i < n && extraFlags[p.src[p.i]]&safeMask != 0 {
						p.i++
					}
				}
			}
			if p.i > spanStart {
				p.dst = append(p.dst, p.src[spanStart:p.i]...)
				if skipEscapeChars {
					p.skipCharacter('\\')
					continue
				}
				if p.i >= n {
					continue
				}
			}
		}

		var (
			entityRune rune
			entityLen  int
			entityOK   bool
			eqSize     int
		)
		if openedByEntity && p.src[p.i] == '&' {
			entityRune, entityLen, entityOK = matchHTMLEntity(p.src, p.i)
			if entityOK && entityRune == rune(openEntityChar) {
				eqSize = entityLen
			}
		} else {
			eqSize = endQuoteSize(mode, p.src, p.i)
		}

		if eqSize > 0 {
			afterQuote := p.i + eqSize
			if afterQuote >= n || p.src[afterQuote] == ',' || p.src[afterQuote] == ':' {
				p.dst = append(p.dst, '"')
				p.i = afterQuote
				return true, false, nil
			}

			iQuote := p.i
			oQuote := len(p.dst)
			p.dst = append(p.dst, '"')
			p.i = afterQuote

			iAfterWs := p.skipWhitespaceAndCommentsOnly(p.i, false)

			if iAfterWs == afterQuote &&
				iAfterWs < n && isDigitByte(p.src[iAfterWs]) &&
				oQuote > oBefore+2 && p.dst[oQuote-1] == ',' {
				p.dst[oQuote-1] = '"'
				p.dst = p.dst[:oQuote]
				p.i = afterQuote
				return true, true, nil
			}

			delimEnd := false
			insideBracket := false
			if iAfterWs < n && isDelimiterByte(p.src[iAfterWs]) {
				switch p.src[iAfterWs] {
				case ')':
					scanBracketsTo(oQuote)
					insideBracket = parenDepth > 0
					delimEnd = !insideBracket
				case ']':
					scanBracketsTo(oQuote)
					insideBracket = squareDepth > 0 && p.hasLaterEndQuote(mode, openEntityChar, iQuote)
					delimEnd = !insideBracket
				case '}':
					scanBracketsTo(oQuote)
					insideBracket = curlyDepth > 0 && p.hasLaterEndQuote(mode, openEntityChar, iQuote)
					delimEnd = !insideBracket
				default:
					delimEnd = true
				}
			}

			followedByQuote := false
			embeddedBeforeEndQuote := false
			if iAfterWs < n {
				if isQuoteAt(p.src, iAfterWs) {
					if nextEqSize := endQuoteSize(mode, p.src, iAfterWs); nextEqSize > 0 {
						embeddedBeforeEndQuote = p.nextQuoteIsEndQuote(iAfterWs, nextEqSize)
						followedByQuote = !embeddedBeforeEndQuote
					} else {
						followedByQuote = true
					}
				} else if openedByEntity && p.src[iAfterWs] == '&' {
					if r, eLen, ok := matchHTMLEntity(p.src, iAfterWs); ok && (r == '"' || r == '\'') {
						if r == rune(openEntityChar) {
							embeddedBeforeEndQuote = p.nextQuoteIsEndQuote(iAfterWs, eLen)
							followedByQuote = !embeddedBeforeEndQuote
						} else {
							followedByQuote = true
						}
					}
				}
			}

			if stopAtDelimiter ||
				iAfterWs >= n ||
				delimEnd ||
				followedByQuote ||
				isDigitByte(p.src[iAfterWs]) {
				p.parseWhitespaceAndSkipComments(false)
				return true, true, nil
			}

			if !insideBracket {
				if iPrevChar := prevNonWhitespaceIndex(p.src, iQuote-1); iPrevChar != -1 {
					prevChar := p.src[iPrevChar]
					if prevChar == ',' {
						p.i = iBefore
						p.dst = p.dst[:oBefore]
						return p.parseStringPart(false, iPrevChar)
					}
					if !embeddedBeforeEndQuote && isDelimiterByte(prevChar) {
						p.i = iBefore
						p.dst = p.dst[:oBefore]
						return p.parseStringPart(true, -1)
					}
				}
			}

			p.dst[oQuote] = '\\'
			p.dst = append(p.dst, '"')
			p.i = afterQuote
			if skipEscapeChars {
				p.skipCharacter('\\')
			}
			continue
		}

		if stopAtDelimiter && isUnquotedDelimiterByte(p.src[p.i]) {
			if p.i > iBefore+quoteSize && p.src[p.i-1] == ':' &&
				hasURLPrefix(p.src[iBefore+quoteSize:min(p.i+2, n)]) {
				urlStart := p.i
				for p.i < n && isURLCharByte(p.src[p.i]) {
					p.i++
				}
				p.dst = append(p.dst, p.src[urlStart:p.i]...)
			}
			p.insertBeforeLastWhitespace('"')
			return true, true, nil
		}

		if entityOK {
			if err := p.appendDecodedEntityRune(entityRune, p.i, oBefore); err != nil {
				return false, false, err
			}
			p.i += entityLen
			continue
		}

		b := p.src[p.i]
		if b == '\\' {
			if p.i+1 >= n {
				p.insertBeforeLastWhitespace('"')
				p.i++
				return true, false, nil
			}
			next := p.src[p.i+1]
			if isValidEscapeByte(next) {
				p.dst = append(p.dst, '\\', next)
				p.i += 2
				if skipEscapeChars {
					p.skipCharacter('\\')
				}
				continue
			}
			if next == 'u' {
				hexCount := 0
				for hexCount < 4 && p.i+2+hexCount < n && isHexByte(p.src[p.i+2+hexCount]) {
					hexCount++
				}
				switch {
				case hexCount == 4:
					p.dst = append(p.dst, p.src[p.i:p.i+6]...)
					p.i += 6
				case p.i+2+hexCount >= n:
					p.i = n
				default:
					errPos := p.i
					p.dst = p.dst[:oBefore]
					return false, false, invalidUnicodeSequenceError(p.src, errPos, hexCount)
				}
				if skipEscapeChars {
					p.skipCharacter('\\')
				}
				continue
			}

			if stopAtIndex != -1 && p.i == stopAtIndex-1 && isDelimiterByte(p.src[stopAtIndex]) {
				p.insertBeforeLastWhitespace('"')
				p.i = stopAtIndex
				return true, p.src[stopAtIndex] == '+', nil
			}

			p.i++
			if err := p.appendStringChar(oBefore); err != nil {
				return false, false, err
			}
			if skipEscapeChars {
				p.skipCharacter('\\')
			}
			continue
		}

		if err := p.appendStringChar(oBefore); err != nil {
			return false, false, err
		}
		if skipEscapeChars {
			p.skipCharacter('\\')
		}
	}
}

const maxHTMLEntityLen = 12

func matchHTMLEntity(src []byte, pos int) (rune, int, bool) {
	rem := src[pos:]
	if len(rem) < 4 || rem[0] != '&' {
		return 0, 0, false
	}
	limit := min(len(rem), maxHTMLEntityLen)
	semi := -1
	for j := 1; j < limit; j++ {
		if rem[j] == ';' {
			semi = j
			break
		}
	}
	if semi < 3 {
		return 0, 0, false
	}

	if rem[1] == '#' {
		hex := rem[2] == 'x' || rem[2] == 'X'
		digitStart := 2
		if hex {
			digitStart = 3
		}
		if digitStart >= semi {
			return 0, 0, false
		}
		var code uint32
		if hex {
			for j := digitStart; j < semi; j++ {
				b := rem[j]
				var d uint32
				switch {
				case b >= '0' && b <= '9':
					d = uint32(b - '0')
				case b >= 'a' && b <= 'f':
					d = uint32(b-'a') + 10
				case b >= 'A' && b <= 'F':
					d = uint32(b-'A') + 10
				default:
					return 0, 0, false
				}
				code = code*16 + d
				if code > 0x10FFFF {
					return 0, 0, false
				}
			}
		} else {
			for j := digitStart; j < semi; j++ {
				b := rem[j]
				if b < '0' || b > '9' {
					return 0, 0, false
				}
				code = code*10 + uint32(b-'0')
				if code > 0x10FFFF {
					return 0, 0, false
				}
			}
		}
		if code >= 0xD800 && code <= 0xDFFF {
			return 0, 0, false
		}
		return rune(code), semi + 1, true
	}

	switch semi {
	case 3:
		if rem[1] == 'l' && rem[2] == 't' {
			return '<', 4, true
		}
		if rem[1] == 'g' && rem[2] == 't' {
			return '>', 4, true
		}
	case 4:
		if rem[1] == 'a' && rem[2] == 'm' && rem[3] == 'p' {
			return '&', 5, true
		}
	case 5:
		if rem[1] == 'q' && rem[2] == 'u' && rem[3] == 'o' && rem[4] == 't' {
			return '"', 6, true
		}
		if rem[1] == 'a' && rem[2] == 'p' && rem[3] == 'o' && rem[4] == 's' {
			return '\'', 6, true
		}
	}
	return 0, 0, false
}

func (p *parser) appendDecodedEntityRune(r rune, entityPos, oBefore int) error {
	switch {
	case r == '"':
		p.dst = append(p.dst, '\\', '"')
	case r == '\\':
		p.dst = append(p.dst, '\\', '\\')
	case r >= 0 && r < 0x20:
		switch r {
		case '\b':
			p.dst = append(p.dst, '\\', 'b')
		case '\f':
			p.dst = append(p.dst, '\\', 'f')
		case '\n':
			p.dst = append(p.dst, '\\', 'n')
		case '\r':
			p.dst = append(p.dst, '\\', 'r')
		case '\t':
			p.dst = append(p.dst, '\\', 't')
		default:
			if p.escapeControlChars {
				b := byte(r)
				p.dst = append(p.dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
			} else {
				p.dst = p.dst[:oBefore]
				return invalidControlCharError(byte(r), entityPos)
			}
		}
	case r >= 0 && r < 0x80:
		p.dst = append(p.dst, byte(r))
	default:
		p.dst = utf8.AppendRune(p.dst, r)
	}
	return nil
}

func (p *parser) nextQuoteIsEndQuote(pos, qSize int) bool {
	next := pos + qSize
	n := len(p.src)
	for next < n {
		if isWhitespaceByte(p.src[next]) {
			next++
			continue
		}
		if sz := specialWhitespaceSize(p.src, next); sz > 0 {
			next += sz
			continue
		}
		break
	}
	return next >= n || isDelimiterByte(p.src[next])
}

func (p *parser) hasLaterEndQuote(mode quoteMode, openEntityChar byte, pos int) bool {
	if openEntityChar != 0 {
		return p.lastEntityEndQuotePos(mode, openEntityChar) > pos
	}
	return p.lastEndQuotePos(mode) > pos
}

func (p *parser) lastEndQuotePos(mode quoteMode) int {
	if cached := p.lastQuotePos[mode]; cached != 0 {
		if cached < 0 {
			return -1
		}
		return cached - 1
	}

	idx := -1
	switch mode {
	case quoteDouble:
		idx = bytes.LastIndexByte(p.src, '"')
	case quoteSingle:
		idx = bytes.LastIndexByte(p.src, '\'')
	default:
		for j := len(p.src) - 1; j >= 0; j-- {
			if endQuoteSizeSpecial(mode, p.src, j) > 0 {
				idx = j
				break
			}
		}
	}

	if idx < 0 {
		p.lastQuotePos[mode] = -1
		return -1
	}
	p.lastQuotePos[mode] = idx + 1
	return idx
}

func (p *parser) lastEntityEndQuotePos(mode quoteMode, openEntityChar byte) int {
	slot := 0
	if openEntityChar == '\'' {
		slot = 1
	}
	if cached := p.lastEntityQuotePos[slot]; cached != 0 {
		if cached < 0 {
			return -1
		}
		return cached - 1
	}

	idx := -1
	want := rune(openEntityChar)
	for j := len(p.src) - 1; j >= 0; j-- {
		if p.src[j] == '&' {
			if r, _, ok := matchHTMLEntity(p.src, j); ok && r == want {
				idx = j
				break
			}
		} else if endQuoteSize(mode, p.src, j) > 0 {
			idx = j
			break
		}
	}

	if idx < 0 {
		p.lastEntityQuotePos[slot] = -1
		return -1
	}
	p.lastEntityQuotePos[slot] = idx + 1
	return idx
}

func hasUnmatchedCloser(s []byte, closer byte) bool {
	opener := byte('[')
	if closer == '}' {
		opener = '{'
	}
	depth := 0
	for _, b := range s {
		switch b {
		case opener:
			depth++
		case closer:
			if depth == 0 {
				return true
			}
			depth--
		}
	}
	return false
}

func (p *parser) appendStringChar(oBefore int) error {
	b := p.src[p.i]
	switch {
	case b == '"':
		p.dst = append(p.dst, '\\', '"')
		p.i++
	case b < 0x20:
		switch b {
		case '\b':
			p.dst = append(p.dst, '\\', 'b')
		case '\f':
			p.dst = append(p.dst, '\\', 'f')
		case '\n':
			p.dst = append(p.dst, '\\', 'n')
		case '\r':
			p.dst = append(p.dst, '\\', 'r')
		case '\t':
			p.dst = append(p.dst, '\\', 't')
		default:
			if p.escapeControlChars {
				p.dst = append(p.dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0x0f])
			} else {
				errPos := p.i
				p.dst = p.dst[:oBefore]
				return invalidControlCharError(b, errPos)
			}
		}
		p.i++
	case b < 0x80:
		p.dst = append(p.dst, b)
		p.i++
	default:
		r, size := utf8.DecodeRune(p.src[p.i:])
		if r == utf8.RuneError && size == 1 {
			p.dst = append(p.dst, 0xef, 0xbf, 0xbd)
			p.i++
		} else {
			p.dst = append(p.dst, p.src[p.i:p.i+size]...)
			p.i += size
		}
	}
	return nil
}

func invalidUnicodeSequenceError(src []byte, start, hexCount int) *Error {
	n := len(src)
	pos := start + 2
	runes := 2
	for runes < 6 && pos < n {
		r, size := utf8.DecodeRune(src[pos:])
		if r == '"' || r == '\'' || (size == 1 && isWhitespaceByte(src[pos])) {
			break
		}
		pos += size
		runes++
	}
	chars := string(src[start:pos])
	msg := fmt.Sprintf("invalid unicode character %q", chars)
	if hexCount < 4 && runes == 2+hexCount {
		msg += `"`
	}
	return &Error{Message: msg, Position: start, Err: ErrInvalidUnicode}
}

func (p *parser) parseConcatenatedString() error {
	n := len(p.src)

	for p.i < n {
		if b := p.src[p.i]; b != '+' && b > ' ' && b != '/' && b < 0x80 {
			break
		}
		if j := p.skipWhitespaceAndCommentsOnly(p.i, true); j >= n || p.src[j] != '+' {
			break
		}

		p.parseWhitespaceAndSkipComments(true)
		p.i++
		p.parseWhitespaceAndSkipComments(true)

		p.stripLastOccurrence('"', true)
		start := len(p.dst)

		partProcessed, _, err := p.parseStringPart(false, -1)
		if err != nil {
			return err
		}
		if partProcessed {
			if len(p.dst) > start {
				copy(p.dst[start:], p.dst[start+1:])
				p.dst = p.dst[:len(p.dst)-1]
			}
		} else {
			p.dst = append(p.dst, '"')
			break
		}
	}

	return nil
}
