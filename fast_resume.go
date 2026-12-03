package jsonmend

import (
	"math/bits"
	"slices"
	"unsafe"
)

// resumeHint records the container state at a fast-scan failure point so the
// malformed-JSON parser can bulk-commit a valid prefix in one memmove and unwind.
// Bit d (0 <= d < 64 in stack0, 64 <= d < 128 in stack1) is 1 for '{' (object) and 0 for '[' (array).
type resumeHint struct {
	failPos int
	stack0  uint64
	stack1  uint64
	depth   int
}

const minBulkResumeBytes = 512

func measureValidMaxDepth(prefix []byte) int {
	d, maxD := 0, 0
	for i := 0; i < len(prefix); i++ {
		switch prefix[i] {
		case '"':
			i++
			for i < len(prefix) {
				if prefix[i] == '\\' {
					i += 2
					continue
				}
				if prefix[i] == '"' {
					break
				}
				i++
			}
		case '{', '[':
			d++
			if d > maxD {
				maxD = d
			}
		case '}', ']':
			d--
		}
	}
	return maxD
}

func canBulkCommitPrefix(prefix []byte, maxDepth int) (int, bool) {
	return canBulkCommitPrefixArch(prefix, maxDepth)
}

func canBulkCommitPrefixScalar(prefix []byte, maxDepth int) (int, bool) {
	n := len(prefix)
	if n == 0 {
		return 0, true
	}
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(prefix))
	c22 := swarQuote8
	c5c := swarBack8
	c01 := swarOne8
	c80 := swarHigh8

	d, maxD := 0, 0
	i := 0
	for i < n {
		b := prefix[i]
		if b == '"' {
			i++
			hasOpenBracket := false
			for i+8 <= n {
				w := loadU64LEPtr(base, i)
				// Fast-skip 8 bytes when none of '"', '\\', '{', '[', '(' can occur.
				// Note: '('=0x28, '"' =0x22, '['=0x5B, '\\'=0x5C, '{'=0x7B.
				m := (((w ^ c22) - c01) |
					((w ^ c5c) - c01) |
					((w ^ 0x7b7b7b7b7b7b7b7b) - c01) |
					((w ^ 0x5b5b5b5b5b5b5b5b) - c01) |
					((w ^ 0x2828282828282828) - c01)) &^ w & c80
				if m == 0 {
					i += 8
					continue
				}
				tz := bits.TrailingZeros64(m) >> 3
				i += tz
				c := prefix[i]
				if c == '"' {
					goto strClosedScalar
				}
				if c == '\\' {
					i += 2
					continue
				}
				hasOpenBracket = true
				i++
			}
			for i < n {
				c := prefix[i]
				if c == '"' {
					break
				}
				if c == '\\' {
					i += 2
					continue
				}
				if c == '{' || c == '[' || c == '(' {
					hasOpenBracket = true
				}
				i++
			}
		strClosedScalar:
			if hasOpenBracket {
				after := i + 1
				if after >= n || (prefix[after] != ',' && prefix[after] != ':') {
					return 0, false
				}
			}
			i++
			continue
		}
		switch b {
		case '{', '[':
			d++
			if d > maxDepth {
				return 0, false
			}
			if d > maxD {
				maxD = d
			}
		case '}', ']':
			d--
		case ',':
			if i > 0 && isWhitespaceByte(prefix[i-1]) {
				return 0, false
			}
		}
		i++
	}
	return maxD, true
}

type bulkResumeMode uint8

const (
	resumeNone bulkResumeMode = iota
	resumeAfterColon
	resumeAtComma
	resumeAfterOpen
)

func (p *parser) tryResumeFromHint(hint resumeHint) (bool, error) {
	if hint.failPos < minBulkResumeBytes || hint.depth <= 0 || hint.depth > 128 {
		return false, nil
	}
	src := p.src
	prevPos := hint.failPos - 1
	for prevPos >= 0 && isWhitespaceByte(src[prevPos]) {
		prevPos--
	}
	if prevPos < minBulkResumeBytes-1 {
		return false, nil
	}

	topIsObj := false
	if hint.depth <= 64 {
		topIsObj = (hint.stack0>>uint(hint.depth-1))&1 != 0
	} else {
		topIsObj = (hint.stack1>>uint(hint.depth-65))&1 != 0
	}

	var commitPos int
	var mode bulkResumeMode
	switch src[prevPos] {
	case ':':
		if !topIsObj {
			return false, nil
		}
		commitPos = prevPos + 1
		mode = resumeAfterColon
	case ',':
		if prevPos == 0 || isWhitespaceByte(src[prevPos-1]) {
			return false, nil
		}
		commitPos = prevPos
		mode = resumeAtComma
	case '{':
		if !topIsObj {
			return false, nil
		}
		commitPos = prevPos + 1
		mode = resumeAfterOpen
	case '[':
		if topIsObj {
			return false, nil
		}
		commitPos = prevPos + 1
		mode = resumeAfterOpen
	default:
		return false, nil
	}

	maxD, ok := canBulkCommitPrefix(src[:commitPos], p.maxDepth)
	if !ok {
		return false, nil
	}

	p.dst = append(p.dst, src[:commitPos]...)
	p.i = commitPos
	p.maxContainerDepth = max(maxD, hint.depth)

	startUnwindDepth := hint.depth
	switch mode {
	case resumeAfterColon:
		processedValue, err := p.parseValue(hint.depth)
		if err != nil {
			return true, err
		}
		if !processedValue {
			p.flushHeldWS()
			p.dst = append(p.dst, "null"...)
		}
	case resumeAfterOpen:
		p.parseWhitespaceAndSkipComments(true)
		if p.skipCharacter(',') {
			p.parseWhitespaceAndSkipComments(true)
		}
		if topIsObj {
			if err := p.parseObjectBody(hint.depth, true); err != nil {
				return true, err
			}
		} else {
			if err := p.parseArrayBody(hint.depth, true); err != nil {
				return true, err
			}
		}
		p.parseWhitespaceAndSkipComments(true)
		startUnwindDepth = hint.depth - 1
	case resumeAtComma:
		// Directly enter parseObjectBody / parseArrayBody with initial=false at startUnwindDepth.
	}

	for d := startUnwindDepth; d >= 1; d-- {
		var isObj bool
		if d <= 64 {
			isObj = (hint.stack0>>uint(d-1))&1 != 0
		} else {
			isObj = (hint.stack1>>uint(d-65))&1 != 0
		}
		if isObj {
			if err := p.parseObjectBody(d, false); err != nil {
				return true, err
			}
		} else {
			if err := p.parseArrayBody(d, false); err != nil {
				return true, err
			}
		}
		if d > 1 {
			p.parseWhitespaceAndSkipComments(true)
		}
	}
	p.parseWhitespaceAndSkipComments(true)
	return true, p.finishRootAfterValue()
}

// lifoToStackBits converts the SWAR shift-register stack (bit 0 = innermost container,
// 1 = object, 0 = array; overflow = levels >= 64) into indexed (stack0, stack1, overflow128).
func lifoToStackBits(stack uint64, overflow []byte, depth int) (stack0, stack1 uint64, over128 []byte) {
	if depth <= 0 {
		return 0, 0, nil
	}
	if depth <= 64 {
		return bits.Reverse64(stack) >> uint(64-depth), 0, nil
	}
	stack0 = bits.Reverse64(stack)
	n1 := min(len(overflow), 64)
	for j := 0; j < n1; j++ {
		if overflow[j] == kindObject {
			stack1 |= uint64(1) << uint(j)
		}
	}
	if len(overflow) > 64 {
		over128 = overflow[64:]
	}
	return stack0, stack1, over128
}

func writeClosersBits(out []byte, pos int, stack0, stack1 uint64, overflow []byte, depth int) int {
	for d := depth - 1; d >= 128; d-- {
		out[pos] = overflow[d-128]
		pos++
	}
	limit1 := min(depth, 128)
	for d := limit1 - 1; d >= 64; d-- {
		out[pos] = ']' | byte(((stack1>>uint(d-64))&1)<<5)
		pos++
	}
	limit0 := min(depth, 64)
	for d := limit0 - 1; d >= 0; d-- {
		out[pos] = ']' | byte(((stack0>>uint(d))&1)<<5)
		pos++
	}
	return pos
}

func emitTruncatedBits(dst, head []byte, mid string, tail []byte, stack0, stack1 uint64, overflow []byte, depth int) []byte {
	clearAVXUpperBits()
	needed := len(head) + len(mid) + depth + len(tail)
	if dst == nil {
		out := make([]byte, needed)
		pos := copy(out, head)
		pos += copy(out[pos:], mid)
		pos = writeClosersBits(out, pos, stack0, stack1, overflow, depth)
		copy(out[pos:], tail)
		return out
	}
	if cap(dst)-len(dst) < needed {
		dst = slices.Grow(dst, needed)
	}
	orig := len(dst)
	out := dst[:orig+needed]
	pos := orig + copy(out[orig:], head)
	pos += copy(out[pos:], mid)
	pos = writeClosersBits(out, pos, stack0, stack1, overflow, depth)
	copy(out[pos:], tail)
	return out
}

func emitTruncatedKeyBits(dst, head []byte, mid string, ws []byte, stack0, stack1 uint64, overflow []byte, depth int) []byte {
	clearAVXUpperBits()
	needed := len(head) + len(mid) + len(ws) + 4 + depth
	if dst == nil {
		out := make([]byte, needed)
		pos := copy(out, head)
		pos += copy(out[pos:], mid)
		pos += copy(out[pos:], ws)
		pos += copy(out[pos:], "null")
		writeClosersBits(out, pos, stack0, stack1, overflow, depth)
		return out
	}
	if cap(dst)-len(dst) < needed {
		dst = slices.Grow(dst, needed)
	}
	orig := len(dst)
	out := dst[:orig+needed]
	pos := orig + copy(out[orig:], head)
	pos += copy(out[pos:], mid)
	pos += copy(out[pos:], ws)
	pos += copy(out[pos:], "null")
	writeClosersBits(out, pos, stack0, stack1, overflow, depth)
	return out
}

//go:noinline
func emitTruncatedStrBits(head, mid, tail string, stack0, stack1 uint64, overflow []byte, depth int) string {
	clearAVXUpperBits()
	if depth == 0 {
		if tail == "" {
			return head + mid
		}
		return head + mid + tail
	}
	if depth == 1 {
		if stack0&1 != 0 {
			if tail == "" {
				switch mid {
				case `"`:
					return head + `"}`
				case "":
					return head + `}`
				case "null":
					return head + `null}`
				case "0":
					return head + `0}`
				}
				return head + mid + `}`
			}
			return head + mid + `}` + tail
		}
		if tail == "" {
			switch mid {
			case `"`:
				return head + `"]`
			case "":
				return head + `]`
			case "null":
				return head + `null]`
			case "0":
				return head + `0]`
			}
			return head + mid + `]`
		}
		return head + mid + `]` + tail
	}
	if depth <= 128 {
		var buf [128]byte
		n := writeClosersBits(buf[:], 0, stack0, stack1, overflow, depth)
		if head == "" && mid == "" && tail == "" {
			return string(buf[:n])
		}
		//nolint:gosec // non-empty head/mid/tail + n>=2 guarantees concatstrings allocates and copies buf
		closers := unsafe.String(&buf[0], n)
		if tail == "" {
			return head + mid + closers
		}
		return head + mid + closers + tail
	}
	tmp := make([]byte, depth)
	writeClosersBits(tmp, 0, stack0, stack1, overflow, depth)
	//nolint:gosec // tmp is exclusively owned
	closers := unsafe.String(unsafe.SliceData(tmp), len(tmp))
	if tail == "" {
		return head + mid + closers
	}
	return head + mid + closers + tail
}

//go:noinline
func emitTruncatedKeyStrBits(head, mid, ws string, stack0, stack1 uint64, overflow []byte, depth int) string {
	clearAVXUpperBits()
	if depth == 1 {
		if stack0&1 != 0 {
			if ws == "" {
				if mid == `":` {
					return head + `":null}`
				}
				return head + mid + "null}"
			}
			return head + mid + ws + "null}"
		}
		if ws == "" {
			return head + mid + "null]"
		}
		return head + mid + ws + "null]"
	}
	if depth <= 128 {
		var buf [128]byte
		n := writeClosersBits(buf[:], 0, stack0, stack1, overflow, depth)
		//nolint:gosec // non-empty "null" + n>=2 guarantees concatstrings allocates and copies buf
		closers := unsafe.String(&buf[0], n)
		if ws == "" {
			return head + mid + "null" + closers
		}
		return head + mid + ws + "null" + closers
	}
	tmp := make([]byte, depth)
	writeClosersBits(tmp, 0, stack0, stack1, overflow, depth)
	//nolint:gosec // tmp is exclusively owned
	closers := unsafe.String(unsafe.SliceData(tmp), len(tmp))
	if ws == "" {
		return head + mid + "null" + closers
	}
	return head + mid + ws + "null" + closers
}

func emitTruncatedAny(dst, src []byte, srcStr string, wantStr bool, headEnd int, mid string, tailStart, tailEnd int, stack0, stack1 uint64, overflow []byte, depth int) ([]byte, string, fastScanStatus) {
	if wantStr {
		return nil, emitTruncatedStrBits(srcStr[:headEnd], mid, srcStr[tailStart:tailEnd], stack0, stack1, overflow, depth), fastRepaired
	}
	return emitTruncatedBits(dst, src[:headEnd], mid, src[tailStart:tailEnd], stack0, stack1, overflow, depth), "", fastRepaired
}

func emitTruncatedKeyAny(dst, src []byte, srcStr string, wantStr bool, headEnd int, mid string, wsStart, wsEnd int, stack0, stack1 uint64, overflow []byte, depth int) ([]byte, string, fastScanStatus) {
	if wantStr {
		return nil, emitTruncatedKeyStrBits(srcStr[:headEnd], mid, srcStr[wsStart:wsEnd], stack0, stack1, overflow, depth), fastRepaired
	}
	return emitTruncatedKeyBits(dst, src[:headEnd], mid, src[wsStart:wsEnd], stack0, stack1, overflow, depth), "", fastRepaired
}

func emitTruncatedValueStringAny(dst, src []byte, srcStr string, wantStr bool, strStart, trimEnd int, stack0, stack1 uint64, overflow []byte, depth int) ([]byte, string, fastScanStatus) {
	wsStart := trimEnd
	for wsStart > strStart+1 && charFlags[src[wsStart-1]]&flagWhitespace != 0 {
		wsStart--
	}
	if wsStart > strStart+1 {
		if prev := src[wsStart-1]; prev == '+' || prev == '}' || prev == ']' {
			return nil, "", fastFallback
		}
	}
	return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, `"`, wsStart, trimEnd, stack0, stack1, overflow, depth)
}

func emitTruncatedKeyStringAny(dst, src []byte, srcStr string, wantStr bool, keyStart, trimEnd int, stack0, stack1 uint64, overflow []byte, depth int) ([]byte, string, fastScanStatus) {
	wsStart := trimEnd
	for wsStart > keyStart+1 && charFlags[src[wsStart-1]]&flagWhitespace != 0 {
		wsStart--
	}
	if wsStart > keyStart+1 {
		if prev := src[wsStart-1]; prev == '+' || prev == '}' || prev == ']' {
			return nil, "", fastFallback
		}
	}
	return emitTruncatedKeyAny(dst, src, srcStr, wantStr, wsStart, `":`, wsStart, trimEnd, stack0, stack1, overflow, depth)
}
