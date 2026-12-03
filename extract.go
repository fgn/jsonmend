package jsonmend

import (
	"bytes"
	"errors"
)

var fenceMarker = []byte("```")

func (p *parser) parseExtract() error {
	if len(p.src) == 0 {
		return sentinelError(ErrUnexpectedEnd, 0)
	}

	if ok, err := p.tryExtractFenced(true); err != nil {
		return err
	} else if ok {
		return nil
	}
	if ok, err := p.tryExtractFenced(false); err != nil {
		return err
	} else if ok {
		return nil
	}

	if ok, err := p.tryExtractContainer(); err != nil {
		return err
	} else if ok {
		return nil
	}

	p.resetTo(0)
	return p.parseRoot()
}

func (p *parser) resetTo(pos int) {
	p.i = pos
	p.dst = p.dst[:p.base]
	p.heldWS = p.heldWS[:0]
	p.maxContainerDepth = 0
}

func (p *parser) tryExtractAt(pos int) (bool, error) {
	p.resetTo(pos)
	processed, err := p.parseValue(0)
	if err != nil {
		if errors.Is(err, ErrMaxDepthExceeded) {
			return false, err
		}
		return false, nil
	}
	if !processed {
		return false, nil
	}
	p.flushHeldWS()
	p.trimExtractedWhitespace()
	return true, nil
}

func (p *parser) tryExtractFenced(jsonOnly bool) (bool, error) {
	n := len(p.src)
	search := 0
	for search < n {
		rel := bytes.Index(p.src[search:], fenceMarker)
		if rel < 0 {
			return false, nil
		}
		fencePos := search + rel
		pos := fencePos + len(fenceMarker)

		langStart := pos
		for pos < n && isFuncNameByte(p.src[pos]) {
			pos++
		}
		lang := p.src[langStart:pos]
		if jsonOnly && !isJSONFenceLang(lang) {
			search = skipSkippedFence(p.src, fencePos, pos)
			continue
		}

		bodyPos := p.skipWhitespaceAndCommentsOnly(pos, true)
		if bodyPos >= n {
			return false, nil
		}
		if bytes.HasPrefix(p.src[bodyPos:], fenceMarker) {
			search = bodyPos + len(fenceMarker)
			continue
		}
		if !jsonOnly && p.src[bodyPos] != '{' && p.src[bodyPos] != '[' {
			search = max(bodyPos+1, skipSkippedFence(p.src, fencePos, pos))
			continue
		}

		ok, err := p.tryExtractAt(bodyPos)
		if err != nil || ok {
			return ok, err
		}
		search = max(bodyPos+1, p.i)
	}
	return false, nil
}

func skipSkippedFence(src []byte, fencePos, afterLang int) int {
	rel := bytes.Index(src[afterLang:], fenceMarker)
	if rel < 0 {
		return len(src)
	}
	closeEnd := afterLang + rel + len(fenceMarker)
	if bytes.IndexByte(src[afterLang:afterLang+rel], '\n') < 0 {
		return closeEnd
	}
	// Consume a line-start closing fence only when it does not start another fenced block.
	if isAtLineStart(src, fencePos) {
		if closeEnd >= len(src) || (!isFuncNameByte(src[closeEnd]) && src[closeEnd] != '{' && src[closeEnd] != '[') {
			return closeEnd
		}
	}
	return afterLang
}

func isAtLineStart(src []byte, pos int) bool {
	for i := pos - 1; i >= 0; i-- {
		if src[i] == '\n' {
			return true
		}
		if src[i] != ' ' && src[i] != '\t' && src[i] != '\r' {
			return false
		}
	}
	return true
}

func isJSONFenceLang(lang []byte) bool {
	if len(lang) == 4 && hasPrefixFold(lang, "json") {
		return true
	}
	if len(lang) == 5 && (hasPrefixFold(lang, "jsonc") || hasPrefixFold(lang, "json5")) {
		return true
	}
	return false
}

func (p *parser) tryExtractContainer() (bool, error) {
	n := len(p.src)
	search := 0
	for search < n {
		pos := -1
		for j := search; j < n; j++ {
			if p.src[j] == '{' || p.src[j] == '[' {
				pos = j
				break
			}
		}
		if pos < 0 {
			return false, nil
		}

		ok, err := p.tryExtractAt(pos)
		if err != nil || ok {
			return ok, err
		}
		search = max(pos+1, p.i)
	}
	return false, nil
}

func (p *parser) trimExtractedWhitespace() {
	start := p.base
	for start < len(p.dst) && isWhitespaceByte(p.dst[start]) {
		start++
	}
	end := len(p.dst)
	for end > start && isWhitespaceByte(p.dst[end-1]) {
		end--
	}
	if start > p.base {
		copy(p.dst[p.base:], p.dst[start:end])
	}
	p.dst = p.dst[:p.base+(end-start)]
}
