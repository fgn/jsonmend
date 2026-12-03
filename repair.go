// Package jsonmend validates and repairs malformed JSON-like input into valid RFC 8259 JSON.
package jsonmend

import (
	"bytes"
	"fmt"
	"slices"
	"unicode/utf8"
	"unsafe"
)

var (
	openingMarkdownBlocks = [][]byte{
		[]byte("```"),
		[]byte("[```"),
		[]byte("{```"),
	}
	closingMarkdownBlocks = [][]byte{
		[]byte("```]"),
		[]byte("```}"),
		[]byte("```"),
	}
)

type parser struct {
	src                []byte
	i                  int
	dst                []byte
	heldWS             []byte
	base               int
	maxDepth           int
	maxContainerDepth  int
	escapeControlChars bool
	lastQuotePos       [4]int
	lastEntityQuotePos [2]int
}

const holdWSThreshold = 32

// Repair repairs malformed JSON-like text into valid RFC 8259 JSON.
// If text is already valid RFC 8259 JSON within o.MaxDepth, Repair returns text unchanged without allocating.
func (o Options) Repair(text string) (string, error) {
	//nolint:gosec // read-only zero-copy view of immutable string
	src := unsafe.Slice(unsafe.StringData(text), len(text))
	var hint resumeHint
	if o.ExtractJSON {
		ok := validWithMaxDepth(src, o.maxDepth())
		clearAVXUpperBits()
		if ok {
			return text, nil
		}
	} else {
		outStr, status := tryFastValidOrTruncatedString(text, src, o.maxDepth(), &hint)
		switch status {
		case fastValid:
			clearAVXUpperBits()
			return text, nil
		case fastRepaired:
			return outStr, nil
		}
		clearAVXUpperBits()
	}
	out, err := o.repairIntoWithHint(nil, src, hint)
	if err != nil {
		return "", err
	}
	//nolint:gosec // out is freshly allocated and exclusively owned here
	return unsafe.String(unsafe.SliceData(out), len(out)), nil
}

// RepairBytes repairs malformed JSON-like bytes into valid RFC 8259 JSON.
// The returned slice never aliases src.
func (o Options) RepairBytes(src []byte) ([]byte, error) {
	out, err := o.AppendRepair(nil, src)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AppendRepair appends repaired RFC 8259 JSON for src to dst and returns the extended slice.
func (o Options) AppendRepair(dst, src []byte) ([]byte, error) {
	var hint resumeHint
	if o.ExtractJSON {
		ok := validWithMaxDepth(src, o.maxDepth())
		clearAVXUpperBits()
		if ok {
			return append(dst, src...), nil
		}
	} else {
		out, status := tryFastValidOrTruncatedWithHint(dst, src, o.maxDepth(), &hint)
		switch status {
		case fastValid:
			clearAVXUpperBits()
			return append(dst, src...), nil
		case fastRepaired:
			return out, nil
		}
		clearAVXUpperBits()
	}
	return o.repairIntoWithHint(dst, src, hint)
}

func (o Options) repairIntoWithHint(dst, src []byte, hint resumeHint) ([]byte, error) {
	base := len(dst)
	if dst == nil && len(src) > 0 {
		dst = make([]byte, 0, len(src)+len(src)/8+16)
	} else if len(src) > 0 {
		dst = slices.Grow(dst, len(src))
	}

	p := parser{
		src:                src,
		dst:                dst,
		base:               base,
		maxDepth:           o.maxDepth(),
		escapeControlChars: o.EscapeControlChars,
	}

	var err error
	if o.ExtractJSON {
		err = p.parseExtract()
	} else {
		if hint.failPos >= minBulkResumeBytes {
			if resumed, rerr := p.tryResumeFromHint(hint); resumed {
				if rerr != nil {
					return p.dst[:base], rerr
				}
				return p.dst, nil
			}
			p.dst = p.dst[:base]
			p.i = 0
			p.maxContainerDepth = 0
			p.heldWS = p.heldWS[:0]
		}
		err = p.parseRoot()
	}
	if err != nil {
		return p.dst[:base], err
	}
	return p.dst, nil
}

func (p *parser) parseRoot() error {
	if len(p.src) == 0 {
		return sentinelError(ErrUnexpectedEnd, 0)
	}

	p.parseMarkdownCodeBlock(openingMarkdownBlocks)

	processed, err := p.parseValue(0)
	if err != nil {
		return err
	}
	if !processed {
		return sentinelError(ErrUnexpectedEnd, len(p.src))
	}

	return p.finishRootAfterValue()
}

func (p *parser) finishRootAfterValue() error {

	p.parseMarkdownCodeBlock(closingMarkdownBlocks)

	processedComma := p.parseCharacter(',')
	if processedComma {
		p.parseWhitespaceAndSkipComments(true)
	}

	if p.i < len(p.src) && isStartOfValueAt(p.src, p.i) && p.endsWithCommaOrNewline() {
		if p.maxContainerDepth >= p.maxDepth {
			return sentinelError(ErrMaxDepthExceeded, p.i)
		}
		if !processedComma {
			p.insertBeforeLastWhitespace(',')
		}
		if err := p.parseNewlineDelimitedJSON(); err != nil {
			return err
		}
	} else if processedComma {
		p.stripLastOccurrence(',', false)
	}

	for p.i < len(p.src) && (p.src[p.i] == '}' || p.src[p.i] == ']') {
		p.i++
		p.parseWhitespaceAndSkipComments(true)
	}

	p.parseWhitespaceAndSkipComments(true)

	if p.i >= len(p.src) {
		p.flushHeldWS()
		return nil
	}

	r, _ := utf8.DecodeRune(p.src[p.i:])
	return &Error{
		Message:  fmt.Sprintf("unexpected character %q", string(r)),
		Position: p.i,
		Err:      ErrUnexpectedCharacter,
	}
}

func (p *parser) parseValue(depth int) (bool, error) {
	p.parseWhitespaceAndSkipComments(true)

	if p.i >= len(p.src) {
		return false, nil
	}

	var (
		processed bool
		err       error
	)

	b := p.src[p.i]
	switch b {
	case '{':
		if err = p.parseObject(depth); err != nil {
			return false, err
		}
		processed = true
	case '[':
		if err = p.parseArray(depth); err != nil {
			return false, err
		}
		processed = true
	case '"', '\'', '`', '\\', '&':
		processed, err = p.parseString(false, -1)
		if err != nil {
			return false, err
		}
		if !processed {
			processed, err = p.parseUnquotedString(false, depth)
			if err != nil {
				return false, err
			}
		}
	case '-', '.', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		processed = p.parseNumber()
		if !processed {
			processed, err = p.parseUnquotedString(false, depth)
			if err != nil {
				return false, err
			}
		}
	case 't', 'f', 'n', 'T', 'F', 'N':
		processed = p.parseKeywords()
		if !processed {
			processed, err = p.parseUnquotedString(false, depth)
			if err != nil {
				return false, err
			}
		}
	case '/':
		if err = p.parseRegex(); err != nil {
			return false, err
		}
		processed = true
	default:
		if b >= 0x80 {
			processed, err = p.parseString(false, -1)
			if err != nil {
				return false, err
			}
		}
		if !processed {
			processed, err = p.parseUnquotedString(false, depth)
			if err != nil {
				return false, err
			}
		}
	}

	p.parseWhitespaceAndSkipComments(true)
	return processed, nil
}

func (p *parser) nextNestingDepth(depth, position int) (int, error) {
	if depth >= p.maxDepth {
		return 0, sentinelError(ErrMaxDepthExceeded, position)
	}
	return depth + 1, nil
}

func (p *parser) parseMarkdownCodeBlock(blocks [][]byte) bool {
	p.parseWhitespace(true)

	rem := p.src[p.i:]
	matched := false
	for _, block := range blocks {
		if bytes.HasPrefix(rem, block) {
			p.i += len(block)
			matched = true
			break
		}
	}
	if !matched {
		return false
	}

	if p.i < len(p.src) && isFuncNameStartByte(p.src[p.i]) {
		for p.i < len(p.src) && isFuncNameByte(p.src[p.i]) {
			p.i++
		}
	}

	p.parseWhitespace(true)
	return true
}

func (p *parser) parseWhitespaceAndSkipComments(skipNewline bool) bool {
	if p.i >= len(p.src) || scanHint[p.src[p.i]] < hintWsOrComment {
		return false
	}
	return p.parseWhitespaceAndSkipCommentsSlow(skipNewline)
}

func (p *parser) parseWhitespaceAndSkipCommentsSlow(skipNewline bool) bool {
	n := len(p.src)
	if p.src[p.i] == ' ' {
		if p.i+1 >= n || scanHint[p.src[p.i+1]] < hintWsOrComment {
			if len(p.heldWS) > 0 {
				p.heldWS = append(p.heldWS, ' ')
			} else {
				p.dst = append(p.dst, ' ')
			}
			p.i++
			return true
		}
	}
	start := p.i
	p.parseWhitespace(skipNewline)
	for p.i < n && p.src[p.i] == '/' {
		next := skipCommentAt(p.src, p.i)
		if next == p.i {
			break
		}
		p.i = next
		p.parseWhitespace(skipNewline)
	}
	return p.i > start
}

func (p *parser) parseWhitespace(skipNewline bool) bool {
	if p.i >= len(p.src) {
		return false
	}
	if b := p.src[p.i]; b > ' ' && b < 0x80 {
		return false
	}
	start := p.i
	n := len(p.src)
	wsMask := flagWsNoNewline
	if skipNewline {
		wsMask = flagWhitespace
	}

	for p.i < n {
		spanStart := p.i
		for p.i < n && charFlags[p.src[p.i]]&wsMask != 0 {
			p.i++
		}
		if p.i > spanStart {
			if len(p.heldWS) > 0 {
				p.heldWS = append(p.heldWS, p.src[spanStart:p.i]...)
			} else {
				p.dst = append(p.dst, p.src[spanStart:p.i]...)
			}
		}
		if p.i >= n || p.src[p.i] < 0x80 {
			break
		}
		if sz := specialWhitespaceSize(p.src, p.i); sz > 0 {
			if len(p.heldWS) > 0 {
				p.heldWS = append(p.heldWS, ' ')
			} else {
				p.dst = append(p.dst, ' ')
			}
			p.i += sz
			continue
		}
		break
	}
	return p.i > start
}

func (p *parser) skipWhitespaceAndCommentsOnly(pos int, skipNewline bool) int {
	n := len(p.src)
	wsMask := flagWsNoNewline
	if skipNewline {
		wsMask = flagWhitespace
	}

	for pos < n {
		for pos < n {
			if charFlags[p.src[pos]]&wsMask != 0 {
				pos++
				continue
			}
			if sz := specialWhitespaceSize(p.src, pos); sz > 0 {
				pos += sz
				continue
			}
			break
		}
		if pos < n && p.src[pos] == '/' {
			if next := skipCommentAt(p.src, pos); next > pos {
				pos = next
				continue
			}
		}
		break
	}
	return pos
}

func skipCommentAt(src []byte, pos int) int {
	n := len(src)
	if pos+1 >= n || src[pos] != '/' {
		return pos
	}

	switch src[pos+1] {
	case '*':
		pos += 2
		if idx := bytes.Index(src[pos:], []byte("*/")); idx >= 0 {
			return pos + idx + 2
		}
		return n
	case '/':
		pos += 2
		if idx := bytes.IndexByte(src[pos:], '\n'); idx >= 0 {
			return pos + idx
		}
		return n
	default:
		return pos
	}
}

func (p *parser) parseCharacter(ch byte) bool {
	if p.i < len(p.src) && p.src[p.i] == ch {
		p.flushHeldWS()
		p.dst = append(p.dst, ch)
		p.i++
		return true
	}
	return false
}

func (p *parser) skipCharacter(ch byte) bool {
	if p.i < len(p.src) && p.src[p.i] == ch {
		p.i++
		return true
	}
	return false
}

func (p *parser) skipEllipsis() bool {
	if p.i >= len(p.src) || scanHint[p.src[p.i]] == 0 {
		return false
	}
	return p.skipEllipsisSlow()
}

func (p *parser) skipEllipsisSlow() bool {
	p.parseWhitespaceAndSkipComments(true)
	if p.i+2 >= len(p.src) || p.src[p.i] != '.' || p.src[p.i+1] != '.' || p.src[p.i+2] != '.' {
		return false
	}
	p.i += 3
	p.parseWhitespaceAndSkipComments(true)
	p.skipCharacter(',')
	return true
}

func (p *parser) flushHeldWS() {
	if len(p.heldWS) > 0 {
		p.dst = append(p.dst, p.heldWS...)
		p.heldWS = p.heldWS[:0]
	}
}

func (p *parser) insertBeforeLastWhitespace(ch byte) int {
	idx := len(p.dst)
	if len(p.heldWS) == 0 && (idx == p.base || !isWhitespaceByte(p.dst[idx-1])) {
		p.dst = append(p.dst, ch)
		return idx
	}
	for idx > p.base && isWhitespaceByte(p.dst[idx-1]) {
		idx--
	}
	if len(p.heldWS) == 0 && len(p.dst)-idx > holdWSThreshold {
		p.heldWS = append(p.heldWS, p.dst[idx:]...)
		p.dst = p.dst[:idx]
		p.dst = append(p.dst, ch)
		return idx
	}
	p.dst = append(p.dst, 0)
	copy(p.dst[idx+1:], p.dst[idx:])
	p.dst[idx] = ch
	return idx
}

func (p *parser) stripLastOccurrence(ch byte, stripRemaining bool) {
	idx := len(p.dst) - 1
	for idx >= p.base && isWhitespaceByte(p.dst[idx]) {
		idx--
	}
	if idx >= p.base && p.dst[idx] == ch {
		if stripRemaining {
			p.dst = p.dst[:idx]
			p.heldWS = p.heldWS[:0]
		} else {
			copy(p.dst[idx:], p.dst[idx+1:])
			p.dst = p.dst[:len(p.dst)-1]
		}
	}
}

func (p *parser) endsWithCommaOrNewline() bool {
	for idx := len(p.heldWS) - 1; idx >= 0; idx-- {
		b := p.heldWS[idx]
		if isWsNoNewlineByte(b) {
			continue
		}
		return b == '\n'
	}
	idx := len(p.dst) - 1
	for idx >= p.base && isWsNoNewlineByte(p.dst[idx]) {
		idx--
	}
	return idx >= p.base && (p.dst[idx] == ',' || p.dst[idx] == '\n')
}

func prevNonWhitespaceIndex(src []byte, start int) int {
	for i := start; i >= 0; i-- {
		if !isWhitespaceByte(src[i]) {
			return i
		}
	}
	return -1
}
