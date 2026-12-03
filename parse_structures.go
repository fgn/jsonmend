package jsonmend

func (p *parser) parseObject(depth int) error {
	childDepth, err := p.nextNestingDepth(depth, p.i)
	if err != nil {
		return err
	}
	if childDepth > p.maxContainerDepth {
		p.maxContainerDepth = childDepth
	}

	p.flushHeldWS()
	p.dst = append(p.dst, '{')
	p.i++
	p.parseWhitespaceAndSkipComments(true)

	if p.skipCharacter(',') {
		p.parseWhitespaceAndSkipComments(true)
	}

	return p.parseObjectBody(childDepth, true)
}

func (p *parser) parseObjectBody(childDepth int, initial bool) error {
	var err error
	for p.i < len(p.src) && p.src[p.i] != '}' {
		if !initial {
			if p.skipCharacter(',') {
				commaPos := p.insertBeforeLastWhitespace(',')
				// Trim indentation spaces/tabs after a trailing newline so source indentation after ',' isn't duplicated.
				if len(p.heldWS) > 0 {
					p.heldWS = trimTrailingIndentAfterNewline(p.heldWS, 0)
				} else {
					p.dst = trimTrailingIndentAfterNewline(p.dst, commaPos+1)
				}
				p.parseWhitespaceAndSkipComments(true)
			} else {
				p.insertBeforeLastWhitespace(',')
			}
		} else {
			initial = false
		}

		for p.skipEllipsis() {
		}

		var processedKey bool
		if p.i < len(p.src) {
			b := p.src[p.i]
			if b == '"' || b == '\'' || b == '`' || b == '\\' || b == '&' || b >= 0x80 {
				processedKey, err = p.parseString(false, -1)
				if err != nil {
					return err
				}
			}
		}
		if !processedKey {
			processedKey, err = p.parseUnquotedString(true, childDepth)
			if err != nil {
				return err
			}
		}
		if !processedKey {
			if p.i >= len(p.src) ||
				p.src[p.i] == '}' ||
				p.src[p.i] == '{' ||
				p.src[p.i] == ']' ||
				p.src[p.i] == '[' {
				p.stripLastOccurrence(',', false)
			} else {
				return sentinelError(ErrObjectKeyExpected, p.i)
			}
			break
		}

		p.parseWhitespaceAndSkipComments(true)
		if !p.parseCharacter(':') {
			if p.i >= len(p.src) || isStartOfValueAt(p.src, p.i) {
				p.insertBeforeLastWhitespace(':')
			} else {
				return sentinelError(ErrColonExpected, p.i)
			}
		}

		processedValue, err := p.parseValue(childDepth)
		if err != nil {
			return err
		}
		if !processedValue {
			p.flushHeldWS()
			p.dst = append(p.dst, "null"...)
		}
	}

	if p.i < len(p.src) && p.src[p.i] == '}' {
		p.flushHeldWS()
		p.dst = append(p.dst, '}')
		p.i++
	} else {
		p.insertBeforeLastWhitespace('}')
	}
	return nil
}

func trimTrailingIndentAfterNewline(buf []byte, minIdx int) []byte {
	for j := len(buf) - 1; j >= minIdx; j-- {
		if buf[j] == '\n' {
			return buf[:j+1]
		}
		if buf[j] != ' ' && buf[j] != '\t' {
			break
		}
	}
	return buf
}

func (p *parser) parseArray(depth int) error {
	childDepth, err := p.nextNestingDepth(depth, p.i)
	if err != nil {
		return err
	}
	if childDepth > p.maxContainerDepth {
		p.maxContainerDepth = childDepth
	}

	p.flushHeldWS()
	p.dst = append(p.dst, '[')
	p.i++
	p.parseWhitespaceAndSkipComments(true)

	if p.skipCharacter(',') {
		p.parseWhitespaceAndSkipComments(true)
	}

	return p.parseArrayBody(childDepth, true)
}

func (p *parser) parseArrayBody(childDepth int, initial bool) error {
	for p.i < len(p.src) && p.src[p.i] != ']' {
		if !initial {
			if !p.parseCharacter(',') {
				p.insertBeforeLastWhitespace(',')
			}
		} else {
			initial = false
		}

		for p.skipEllipsis() {
		}

		processedValue, err := p.parseValue(childDepth)
		if err != nil {
			return err
		}
		if !processedValue {
			p.stripLastOccurrence(',', false)
			break
		}
	}

	if p.i < len(p.src) && p.src[p.i] == ']' {
		p.flushHeldWS()
		p.dst = append(p.dst, ']')
		p.i++
	} else {
		p.insertBeforeLastWhitespace(']')
	}
	return nil
}

func (p *parser) parseNewlineDelimitedJSON() error {
	for {
		if p.parseMarkdownCodeBlock(closingMarkdownBlocks) {
			p.stripLastOccurrence(',', false)
			break
		}
		processedValue, err := p.parseValue(1)
		if err != nil {
			return err
		}
		if !processedValue {
			p.stripLastOccurrence(',', false)
			break
		}
		if !p.parseCharacter(',') {
			p.insertBeforeLastWhitespace(',')
		}
	}

	p.flushHeldWS()
	p.dst = append(p.dst, 0, 0)
	copy(p.dst[p.base+2:], p.dst[p.base:])
	p.dst[p.base] = '['
	p.dst[p.base+1] = '\n'
	p.dst = append(p.dst, '\n', ']')
	return nil
}
