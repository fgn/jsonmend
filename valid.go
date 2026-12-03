package jsonmend

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"unsafe"
)

const (
	kindObject byte = '}'
	kindArray  byte = ']'

	swarLo8     uint64 = 0x0101010101010101
	swarHi8     uint64 = 0x8080808080808080
	swarPackMul uint64 = 0x0002040810204081
)

// Package-level SWAR constants loaded into local registers before hot loops so
// the Go compiler does not rematerialize 10-byte 64-bit immediates per iteration.
var (
	swarSpace8 uint64 = 0x2020202020202020
	swarQuote8 uint64 = 0x2222222222222222
	swarBack8  uint64 = 0x5c5c5c5c5c5c5c5c
	swarTick8  uint64 = 0x2727272727272727
	swarOne8   uint64 = 0x0101010101010101
	swarHigh8  uint64 = 0x8080808080808080
	swarZero8  uint64 = 0x3030303030303030
	swarSix8   uint64 = 0x0606060606060606
	swarHiNib8 uint64 = 0xf0f0f0f0f0f0f0f0
)

type strScanKind uint8

const (
	strInvalid strScanKind = iota
	strClosed
	strTruncated
)

type fastScanStatus uint8

const (
	fastFallback fastScanStatus = iota
	fastValid
	fastRepaired
)

// Valid reports whether src is valid RFC 8259 JSON within DefaultMaxDepth.
func Valid(src []byte) bool {
	ok := validWithMaxDepth(src, DefaultMaxDepth)
	clearAVXUpperBits()
	return ok
}

// Valid reports whether src is valid RFC 8259 JSON within o.MaxDepth.
func (o Options) Valid(src []byte) bool {
	ok := validWithMaxDepth(src, o.maxDepth())
	clearAVXUpperBits()
	return ok
}

// ValidString reports whether s is valid RFC 8259 JSON within DefaultMaxDepth without allocating.
func ValidString(s string) bool {
	//nolint:gosec // read-only zero-copy view of immutable string
	ok := validWithMaxDepth(unsafe.Slice(unsafe.StringData(s), len(s)), DefaultMaxDepth)
	clearAVXUpperBits()
	return ok
}

// ValidString reports whether s is valid RFC 8259 JSON within o.MaxDepth without allocating.
func (o Options) ValidString(s string) bool {
	//nolint:gosec // read-only zero-copy view of immutable string
	ok := validWithMaxDepth(unsafe.Slice(unsafe.StringData(s), len(s)), o.maxDepth())
	clearAVXUpperBits()
	return ok
}

func validWithMaxDepth(src []byte, maxDepth int) bool {
	n := len(src)
	i := skipWS(src, 0)
	if i >= n {
		return false
	}

	// O(1) trailing closer check rejects truncated streams before scanning the body.
	switch src[i] {
	case '{', '[', '"':
		end := n - 1
		for end > i && charFlags[src[end]]&flagWhitespace != 0 {
			end--
		}
		var want byte
		switch src[i] {
		case '{':
			want = '}'
		case '[':
			want = ']'
		default:
			want = '"'
		}
		if end == i || src[end] != want {
			return false
		}
		src = src[:end+1]
		n = len(src)
	}

	if ok, handled := validFastPath(src[i:], maxDepth); handled {
		return ok
	}

	// Register bit-stack covers nesting depths 0..64 with zero stack zeroing and
	// no overflow slice live on the hot path. Bit 0 is the innermost container (1=object, 0=array).
	limit := min(maxDepth, 64)
	var stack uint64
	depth := 0

	for {
		switch src[i] {
		case '{':
			if depth >= limit {
				if depth >= maxDepth {
					return false
				}
				return validDeep(src, i, stack, depth, maxDepth)
			}
			stack = (stack << 1) | 1
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			if src[i] == '}' {
				i++
				depth--
				stack >>= 1
				break
			}
			if src[i] != '"' {
				return false
			}
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return false
			}
			i = pos
			if i >= n {
				return false
			}
			if src[i] != ':' {
				if src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n || src[i] != ':' {
					return false
				}
			}
			i++
			if i < n && src[i] == ' ' {
				i++
			}
			i = skipWS(src, i)
			if i >= n {
				return false
			}
			continue

		case '[':
			if depth >= limit {
				if depth >= maxDepth {
					return false
				}
				return validDeep(src, i, stack, depth, maxDepth)
			}
			// Fast SWAR nested numeric-tuple array automaton (e.g. GeoJSON [[lon,lat],...]).
			if depth > 0 && stack&1 == 0 && i+24 <= n {
				if nb := src[i+1]; nb == '-' || nb-'0' <= 9 {
					pos, closed := scanCoordArraySWAR(src, i)
					i = pos
					if closed {
						break
					}
				}
			}
			stack <<= 1
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				break
			}
			continue

		case '"':
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return false
			}
			i = pos

		case 't':
			if i+4 > n || src[i+1] != 'r' || src[i+2] != 'u' || src[i+3] != 'e' {
				return false
			}
			i += 4

		case 'f':
			if i+5 > n || src[i+1] != 'a' || src[i+2] != 'l' || src[i+3] != 's' || src[i+4] != 'e' {
				return false
			}
			i += 5

		case 'n':
			if i+4 > n || src[i+1] != 'u' || src[i+2] != 'l' || src[i+3] != 'l' {
				return false
			}
			i += 4

		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			if src[i] == '-' {
				i++
				if i >= n {
					return false
				}
			}
			switch {
			case src[i] == '0':
				i++
			case src[i]-'1' <= 8:
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			default:
				return false
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n || src[i]-'0' > 9 {
					return false
				}
				i++
				if i < n && src[i]-'0' <= 9 {
					i = scanDigits(src, i)
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n || src[i]-'0' > 9 {
					return false
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}

		default:
			return false
		}

		for {
			i = skipWS(src, i)
			if depth == 0 {
				return i == n
			}
			if i >= n {
				return false
			}
			if stack&1 != 0 {
				if src[i] == '}' {
					i++
					depth--
					stack >>= 1
					continue
				}
				if src[i] != ',' {
					return false
				}
				i = skipWS(src, i+1)
				if i >= n || src[i] != '"' {
					return false
				}
				pos, kind := scanValidStringOrEOF(src, i)
				if kind != strClosed {
					return false
				}
				i = pos
				if i >= n {
					return false
				}
				if src[i] != ':' {
					if src[i] == ' ' {
						i++
					}
					i = skipWS(src, i)
					if i >= n || src[i] != ':' {
						return false
					}
				}
				i++
				if i < n && src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n {
					return false
				}
				break
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				continue
			}
			if src[i] != ',' {
				return false
			}
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			break
		}
	}
}

//go:noinline
func validDeep(src []byte, i int, stack uint64, depth, maxDepth int) bool {
	n := len(src)
	var overflow []byte

	for {
		switch src[i] {
		case '{':
			if depth >= maxDepth {
				return false
			}
			if depth < 64 {
				stack = (stack << 1) | 1
			} else {
				overflow = append(overflow, kindObject)
			}
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			if src[i] == '}' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				break
			}
			if src[i] != '"' {
				return false
			}
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return false
			}
			i = skipWS(src, pos)
			if i >= n || src[i] != ':' {
				return false
			}
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			continue

		case '[':
			if depth >= maxDepth {
				return false
			}
			if depth < 64 {
				stack <<= 1
			} else {
				overflow = append(overflow, kindArray)
			}
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			if src[i] == ']' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				break
			}
			continue

		case '"':
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return false
			}
			i = pos

		case 't':
			if i+4 > n || src[i+1] != 'r' || src[i+2] != 'u' || src[i+3] != 'e' {
				return false
			}
			i += 4

		case 'f':
			if i+5 > n || src[i+1] != 'a' || src[i+2] != 'l' || src[i+3] != 's' || src[i+4] != 'e' {
				return false
			}
			i += 5

		case 'n':
			if i+4 > n || src[i+1] != 'u' || src[i+2] != 'l' || src[i+3] != 'l' {
				return false
			}
			i += 4

		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			if src[i] == '-' {
				i++
				if i >= n {
					return false
				}
			}
			switch {
			case src[i] == '0':
				i++
			case src[i]-'1' <= 8:
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			default:
				return false
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n || src[i]-'0' > 9 {
					return false
				}
				i++
				if i < n && src[i]-'0' <= 9 {
					i = scanDigits(src, i)
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n || src[i]-'0' > 9 {
					return false
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}

		default:
			return false
		}

		for {
			i = skipWS(src, i)
			if depth == 0 {
				return i == n
			}
			if i >= n {
				return false
			}
			isObj := stack&1 != 0
			if depth > 64 {
				isObj = overflow[depth-65] == kindObject
			}
			if isObj {
				if src[i] == '}' {
					i++
					depth--
					if depth < 64 {
						stack >>= 1
					} else {
						overflow = overflow[:depth-64]
					}
					continue
				}
				if src[i] != ',' {
					return false
				}
				i = skipWS(src, i+1)
				if i >= n || src[i] != '"' {
					return false
				}
				pos, kind := scanValidStringOrEOF(src, i)
				if kind != strClosed {
					return false
				}
				i = skipWS(src, pos)
				if i >= n || src[i] != ':' {
					return false
				}
				i = skipWS(src, i+1)
				if i >= n {
					return false
				}
				break
			}
			if src[i] == ']' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				continue
			}
			if src[i] != ',' {
				return false
			}
			i = skipWS(src, i+1)
			if i >= n {
				return false
			}
			break
		}
	}
}

func tryFastValidOrTruncatedWithHint(dst, src []byte, maxDepth int, hint *resumeHint) ([]byte, fastScanStatus) {
	out, _, status := tryFastValidOrTruncatedAny(dst, src, "", false, maxDepth, hint)
	return out, status
}

func tryFastValidOrTruncatedString(srcStr string, src []byte, maxDepth int, hint *resumeHint) (string, fastScanStatus) {
	_, outStr, status := tryFastValidOrTruncatedAny(nil, src, srcStr, true, maxDepth, hint)
	return outStr, status
}

func recordSWARHint(hint *resumeHint, i int, stack uint64, overflow []byte, depth int) {
	if hint != nil && i >= minBulkResumeBytes && depth > 0 && depth <= 128 {
		s0, s1, _ := lifoToStackBits(stack, overflow, depth)
		*hint = resumeHint{
			failPos: i,
			stack0:  s0,
			stack1:  s1,
			depth:   depth,
		}
	}
}

func tryFastValidOrTruncatedAny(dst, src []byte, srcStr string, wantStr bool, maxDepth int, hint *resumeHint) ([]byte, string, fastScanStatus) {
	if outB, outS, st, handled := tryFastValidOrTruncatedSIMD(dst, src, srcStr, wantStr, maxDepth, hint); handled {
		return outB, outS, st
	}

	n := len(src)
	i := skipWS(src, 0)
	if i >= n {
		return nil, "", fastFallback
	}

	limit := min(maxDepth, 64)
	var stack uint64
	depth := 0

	for {
		switch src[i] {
		case '{':
			if depth >= limit {
				if depth >= maxDepth {
					return nil, "", fastFallback
				}
				return tryFastDeepSWAR(dst, src, srcStr, wantStr, i, stack, depth, maxDepth, hint)
			}
			stack = (stack << 1) | 1
			depth++
			wsStart := i + 1
			i = skipWS(src, wsStart)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			if src[i] == '}' {
				i++
				depth--
				stack >>= 1
				break
			}
			if src[i] != '"' {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			keyStart := i
			pos, kind := scanValidStringOrEOF(src, i)
			if kind == strInvalid {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			if kind == strTruncated {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, keyStart, pos, s0, s1, ov, depth)
			}
			keyEnd := pos
			i = keyEnd
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
			}
			if src[i] != ':' {
				if src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
				}
				if src[i] != ':' {
					return nil, "", fastFallback
				}
			}
			i++
			if i < n && src[i] == ' ' {
				i++
			}
			i = skipWS(src, i)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, n, "null", n, n, s0, s1, ov, depth)
			}
			continue

		case '[':
			if depth >= limit {
				if depth >= maxDepth {
					return nil, "", fastFallback
				}
				return tryFastDeepSWAR(dst, src, srcStr, wantStr, i, stack, depth, maxDepth, hint)
			}
			if depth > 0 && stack&1 == 0 && i+24 <= n {
				if nb := src[i+1]; nb == '-' || nb-'0' <= 9 {
					pos, closed := scanCoordArraySWAR(src, i)
					i = pos
					if closed {
						break
					}
				}
			}
			stack <<= 1
			depth++
			wsStart := i + 1
			i = skipWS(src, wsStart)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				break
			}
			continue

		case '"':
			strStart := i
			pos, kind := scanValidStringOrEOF(src, i)
			if kind == strInvalid {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			if kind == strTruncated {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedValueStringAny(dst, src, srcStr, wantStr, strStart, pos, s0, s1, ov, depth)
			}
			i = pos

		case 't':
			if i+4 > n || src[i+1] != 'r' || src[i+2] != 'u' || src[i+3] != 'e' {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			i += 4

		case 'f':
			if i+5 > n || src[i+1] != 'a' || src[i+2] != 'l' || src[i+3] != 's' || src[i+4] != 'e' {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			i += 5

		case 'n':
			if i+4 > n || src[i+1] != 'u' || src[i+2] != 'l' || src[i+3] != 'l' {
				recordSWARHint(hint, i, stack, nil, depth)
				return nil, "", fastFallback
			}
			i += 4

		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			numStart := i
			if src[i] == '-' {
				i++
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
			}
			switch {
			case src[i] == '0':
				i++
			case src[i]-'1' <= 8:
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			default:
				recordSWARHint(hint, numStart, stack, nil, depth)
				return nil, "", fastFallback
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
				if src[i]-'0' > 9 {
					recordSWARHint(hint, numStart, stack, nil, depth)
					return nil, "", fastFallback
				}
				i++
				if i < n && src[i]-'0' <= 9 {
					i = scanDigits(src, i)
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
				if src[i]-'0' > 9 {
					recordSWARHint(hint, numStart, stack, nil, depth)
					return nil, "", fastFallback
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}

		default:
			recordSWARHint(hint, i, stack, nil, depth)
			return nil, "", fastFallback
		}

		for {
			wsStart := i
			i = skipWS(src, i)
			if depth == 0 {
				if i == n {
					return nil, "", fastValid
				}
				if maxDepth > 1 && hasNewline(src, wsStart, i) && (maxDepth > 64 || measureValidMaxDepth(src[:wsStart]) < maxDepth) {
					return tryFastNDJSONSWAR(dst, src, wantStr, wsStart, i, maxDepth)
				}
				return nil, "", fastFallback
			}
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			if stack&1 != 0 {
				if src[i] == '}' {
					i++
					depth--
					stack >>= 1
					continue
				}
				if src[i] != ',' {
					return nil, "", fastFallback
				}
				commaPos := i
				i = skipWS(src, i+1)
				if i >= n {
					if wsStart != commaPos {
						return nil, "", fastFallback
					}
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, s0, s1, ov, depth)
				}
				if src[i] != '"' {
					recordSWARHint(hint, i, stack, nil, depth)
					return nil, "", fastFallback
				}
				keyStart := i
				pos, kind := scanValidStringOrEOF(src, i)
				if kind == strInvalid {
					recordSWARHint(hint, i, stack, nil, depth)
					return nil, "", fastFallback
				}
				if kind == strTruncated {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, keyStart, pos, s0, s1, ov, depth)
				}
				keyEnd := pos
				i = keyEnd
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
				}
				if src[i] != ':' {
					if src[i] == ' ' {
						i++
					}
					i = skipWS(src, i)
					if i >= n {
						s0, s1, ov := lifoToStackBits(stack, nil, depth)
						return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
					}
					if src[i] != ':' {
						return nil, "", fastFallback
					}
				}
				i++
				if i < n && src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, nil, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "null", n, n, s0, s1, ov, depth)
				}
				break
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				continue
			}
			if src[i] != ',' {
				return nil, "", fastFallback
			}
			commaPos := i
			i = skipWS(src, i+1)
			if i >= n {
				if wsStart != commaPos {
					return nil, "", fastFallback
				}
				s0, s1, ov := lifoToStackBits(stack, nil, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, s0, s1, ov, depth)
			}
			break
		}
	}
}

func hasNewline(src []byte, start, end int) bool {
	if start < end && src[start] == '\n' {
		return true
	}
	for j := start; j < end; j++ {
		if src[j] == '\n' {
			return true
		}
	}
	return false
}

// scanOneValidValue validates a single RFC 8259 JSON value starting at src[i] within
// depth limit <= 64 and returns the byte index right after the value, or -1 if invalid/deep.
func scanOneValidValue(src []byte, i, limit int) int {
	n := len(src)
	var stack uint64
	depth := 0

	for {
		switch src[i] {
		case '{':
			if depth >= limit {
				return -1
			}
			stack = (stack << 1) | 1
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return -1
			}
			if src[i] == '}' {
				i++
				depth--
				stack >>= 1
				break
			}
			if src[i] != '"' {
				return -1
			}
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return -1
			}
			i = pos
			if i >= n {
				return -1
			}
			if src[i] != ':' {
				if src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n || src[i] != ':' {
					return -1
				}
			}
			i++
			if i < n && src[i] == ' ' {
				i++
			}
			i = skipWS(src, i)
			if i >= n {
				return -1
			}
			continue

		case '[':
			if depth >= limit {
				return -1
			}
			if depth > 0 && stack&1 == 0 && i+24 <= n {
				if nb := src[i+1]; nb == '-' || nb-'0' <= 9 {
					pos, closed := scanCoordArraySWAR(src, i)
					i = pos
					if closed {
						break
					}
				}
			}
			stack <<= 1
			depth++
			i = skipWS(src, i+1)
			if i >= n {
				return -1
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				break
			}
			continue

		case '"':
			pos, kind := scanValidStringOrEOF(src, i)
			if kind != strClosed {
				return -1
			}
			i = pos

		case 't':
			if i+4 > n || src[i+1] != 'r' || src[i+2] != 'u' || src[i+3] != 'e' {
				return -1
			}
			i += 4

		case 'f':
			if i+5 > n || src[i+1] != 'a' || src[i+2] != 'l' || src[i+3] != 's' || src[i+4] != 'e' {
				return -1
			}
			i += 5

		case 'n':
			if i+4 > n || src[i+1] != 'u' || src[i+2] != 'l' || src[i+3] != 'l' {
				return -1
			}
			i += 4

		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			if src[i] == '-' {
				i++
				if i >= n {
					return -1
				}
			}
			switch {
			case src[i] == '0':
				i++
			case src[i]-'1' <= 8:
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			default:
				return -1
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n || src[i]-'0' > 9 {
					return -1
				}
				i++
				if i < n && src[i]-'0' <= 9 {
					i = scanDigits(src, i)
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n || src[i]-'0' > 9 {
					return -1
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}

		default:
			return -1
		}

		for {
			if depth == 0 {
				return i
			}
			i = skipWS(src, i)
			if i >= n {
				return -1
			}
			if stack&1 != 0 {
				if src[i] == '}' {
					i++
					depth--
					stack >>= 1
					continue
				}
				if src[i] != ',' {
					return -1
				}
				i++
				if i < n && src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n || src[i] != '"' {
					return -1
				}
				pos, kind := scanValidStringOrEOF(src, i)
				if kind != strClosed {
					return -1
				}
				i = pos
				if i >= n {
					return -1
				}
				if src[i] != ':' {
					if src[i] == ' ' {
						i++
					}
					i = skipWS(src, i)
					if i >= n || src[i] != ':' {
						return -1
					}
				}
				i++
				if i < n && src[i] == ' ' {
					i++
				}
				i = skipWS(src, i)
				if i >= n {
					return -1
				}
				break
			}
			if src[i] == ']' {
				i++
				depth--
				stack >>= 1
				continue
			}
			if src[i] != ',' {
				return -1
			}
			i++
			if i < n && src[i] == ' ' {
				i++
			}
			i = skipWS(src, i)
			if i >= n {
				return -1
			}
			break
		}
	}
}

//go:noinline
func tryFastNDJSONSWAR(dst, src []byte, wantStr bool, firstEnd, i, maxDepth int) ([]byte, string, fastScanStatus) {
	n := len(src)
	lineLimit := min(maxDepth-1, 64)

	var cuts [1024]int
	cuts[0] = firstEnd
	nCuts := 1
	totalCommas := 1
	tailStart := i

	for {
		valEnd := scanOneValidValue(src, i, lineLimit)
		if valEnd < 0 {
			return nil, "", fastFallback
		}
		wsStart := valEnd
		i = skipWS(src, wsStart)
		if i == n {
			break
		}
		if wsStart == i {
			return nil, "", fastFallback
		}
		if nCuts < len(cuts) {
			cuts[nCuts] = wsStart
			nCuts++
			tailStart = i
		}
		totalCommas++
	}

	clearAVXUpperBits()
	needed := n + totalCommas + 4 // "[\n" + totalCommas*',' + "\n]"
	var out []byte
	var pos int
	if dst == nil {
		out = make([]byte, needed)
		pos = 0
	} else {
		if cap(dst)-len(dst) < needed {
			dst = slices.Grow(dst, needed)
		}
		pos = len(dst)
		out = dst[:pos+needed]
	}

	out[pos] = '['
	out[pos+1] = '\n'
	pos += 2

	prev := 0
	for k := 0; k < nCuts; k++ {
		cut := cuts[k]
		pos += copy(out[pos:], src[prev:cut])
		out[pos] = ','
		pos++
		prev = cut
	}
	if totalCommas > nCuts {
		cur := tailStart
		for cur < n {
			valEnd := scanOneValidValue(src, cur, lineLimit)
			next := skipWS(src, valEnd)
			if next == n {
				break
			}
			pos += copy(out[pos:], src[prev:valEnd])
			out[pos] = ','
			pos++
			prev = valEnd
			cur = next
		}
		clearAVXUpperBits()
	}
	pos += copy(out[pos:], src[prev:n])
	out[pos] = '\n'
	out[pos+1] = ']'
	if wantStr {
		//nolint:gosec // out is freshly allocated when wantStr is true (dst == nil)
		return nil, unsafe.String(unsafe.SliceData(out), len(out)), fastRepaired
	}
	return out, "", fastRepaired
}

//go:noinline
func tryFastDeepSWAR(dst, src []byte, srcStr string, wantStr bool, i int, stack uint64, depth, maxDepth int, hint *resumeHint) ([]byte, string, fastScanStatus) {
	n := len(src)
	var overflow []byte

	for {
		switch src[i] {
		case '{':
			if depth >= maxDepth {
				return nil, "", fastFallback
			}
			if depth < 64 {
				stack = (stack << 1) | 1
			} else {
				overflow = append(overflow, kindObject)
			}
			depth++
			wsStart := i + 1
			i = skipWS(src, wsStart)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			if src[i] == '}' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				break
			}
			if src[i] != '"' {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			keyStart := i
			pos, kind := scanValidStringOrEOF(src, i)
			if kind == strInvalid {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			if kind == strTruncated {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, keyStart, pos, s0, s1, ov, depth)
			}
			keyEnd := pos
			i = skipWS(src, keyEnd)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
			}
			if src[i] != ':' {
				return nil, "", fastFallback
			}
			i = skipWS(src, i+1)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, n, "null", n, n, s0, s1, ov, depth)
			}
			continue

		case '[':
			if depth >= maxDepth {
				return nil, "", fastFallback
			}
			if depth < 64 {
				stack <<= 1
			} else {
				overflow = append(overflow, kindArray)
			}
			depth++
			wsStart := i + 1
			i = skipWS(src, wsStart)
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			if src[i] == ']' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				break
			}
			continue

		case '"':
			strStart := i
			pos, kind := scanValidStringOrEOF(src, i)
			if kind == strInvalid {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			if kind == strTruncated {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedValueStringAny(dst, src, srcStr, wantStr, strStart, pos, s0, s1, ov, depth)
			}
			i = pos

		case 't':
			if i+4 > n || src[i+1] != 'r' || src[i+2] != 'u' || src[i+3] != 'e' {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			i += 4

		case 'f':
			if i+5 > n || src[i+1] != 'a' || src[i+2] != 'l' || src[i+3] != 's' || src[i+4] != 'e' {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			i += 5

		case 'n':
			if i+4 > n || src[i+1] != 'u' || src[i+2] != 'l' || src[i+3] != 'l' {
				recordSWARHint(hint, i, stack, overflow, depth)
				return nil, "", fastFallback
			}
			i += 4

		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			numStart := i
			if src[i] == '-' {
				i++
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
			}
			switch {
			case src[i] == '0':
				i++
			case src[i]-'1' <= 8:
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			default:
				recordSWARHint(hint, numStart, stack, overflow, depth)
				return nil, "", fastFallback
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
				if src[i]-'0' > 9 {
					recordSWARHint(hint, numStart, stack, overflow, depth)
					return nil, "", fastFallback
				}
				i++
				if i < n && src[i]-'0' <= 9 {
					i = scanDigits(src, i)
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, s0, s1, ov, depth)
				}
				if src[i]-'0' > 9 {
					recordSWARHint(hint, numStart, stack, overflow, depth)
					return nil, "", fastFallback
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}

		default:
			recordSWARHint(hint, i, stack, overflow, depth)
			return nil, "", fastFallback
		}

		for {
			wsStart := i
			i = skipWS(src, i)
			if depth == 0 {
				if i == n {
					return nil, "", fastValid
				}
				return nil, "", fastFallback
			}
			if i >= n {
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, wsStart, "", wsStart, n, s0, s1, ov, depth)
			}
			isObj := stack&1 != 0
			if depth > 64 {
				isObj = overflow[depth-65] == kindObject
			}
			if isObj {
				if src[i] == '}' {
					i++
					depth--
					if depth < 64 {
						stack >>= 1
					} else {
						overflow = overflow[:depth-64]
					}
					continue
				}
				if src[i] != ',' {
					return nil, "", fastFallback
				}
				commaPos := i
				i = skipWS(src, i+1)
				if i >= n {
					if wsStart != commaPos {
						return nil, "", fastFallback
					}
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, s0, s1, ov, depth)
				}
				if src[i] != '"' {
					recordSWARHint(hint, i, stack, overflow, depth)
					return nil, "", fastFallback
				}
				keyStart := i
				pos, kind := scanValidStringOrEOF(src, i)
				if kind == strInvalid {
					recordSWARHint(hint, i, stack, overflow, depth)
					return nil, "", fastFallback
				}
				if kind == strTruncated {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, keyStart, pos, s0, s1, ov, depth)
				}
				keyEnd := pos
				i = skipWS(src, keyEnd)
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedKeyAny(dst, src, srcStr, wantStr, keyEnd, ":", keyEnd, n, s0, s1, ov, depth)
				}
				if src[i] != ':' {
					return nil, "", fastFallback
				}
				i = skipWS(src, i+1)
				if i >= n {
					s0, s1, ov := lifoToStackBits(stack, overflow, depth)
					return emitTruncatedAny(dst, src, srcStr, wantStr, n, "null", n, n, s0, s1, ov, depth)
				}
				break
			}
			if src[i] == ']' {
				i++
				depth--
				if depth < 64 {
					stack >>= 1
				} else {
					overflow = overflow[:depth-64]
				}
				continue
			}
			if src[i] != ',' {
				return nil, "", fastFallback
			}
			commaPos := i
			i = skipWS(src, i+1)
			if i >= n {
				if wsStart != commaPos {
					return nil, "", fastFallback
				}
				s0, s1, ov := lifoToStackBits(stack, overflow, depth)
				return emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, s0, s1, ov, depth)
			}
			break
		}
	}
}

// scanCoordArraySWAR validates consecutive nested numeric sub-arrays `[num,num,...],[num,num,...],...`
// using hoisted 64-bit SWAR digit masks. Caller guarantees src[i] == '[' and depth < maxDepth.
// Returns (pos, true) when positioned right after the last valid ']', or (pos, false) when
// positioned at an unparsed '[' for the caller's main loop to handle.
func scanCoordArraySWAR(src []byte, i int) (int, bool) {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c30 := swarZero8
	c06 := swarSix8
	cF0 := swarHiNib8

	for i+24 <= n {
		p := i + 1
		for {
			if p+20 > n {
				return i, false
			}
			b := src[p]
			if b == '-' {
				p++
				b = src[p]
			}
			if b-'1' <= 8 {
				p++
				if src[p]-'0' <= 9 {
					p++
					if src[p]-'0' <= 9 {
						p++
						for p < n && src[p]-'0' <= 9 {
							p++
						}
					}
				}
			} else if b == '0' {
				p++
			} else {
				return i, false
			}
			if p+16 <= n && src[p] == '.' {
				p++
				d0 := loadU64LEPtr(base, p) ^ c30
				bad0 := (d0 | (d0 + c06)) & cF0
				if bad0 != 0 {
					k := bits.TrailingZeros64(bad0) >> 3
					if k == 0 {
						return i, false
					}
					p += k
				} else {
					d1 := loadU64LEPtr(base, p+8) ^ c30
					bad1 := (d1 | (d1 + c06)) & cF0
					if bad1 != 0 {
						p += 8 + (bits.TrailingZeros64(bad1) >> 3)
					} else {
						p += 16
						for p+8 <= n {
							dn := loadU64LEPtr(base, p) ^ c30
							badn := (dn | (dn + c06)) & cF0
							if badn != 0 {
								p += bits.TrailingZeros64(badn) >> 3
								goto afterFrac
							}
							p += 8
						}
						for p < n && src[p]-'0' <= 9 {
							p++
						}
					}
				}
			}
		afterFrac:
			if p >= n {
				return i, false
			}
			sep := src[p]
			if sep == ',' {
				p++
				if p < n && src[p] == ' ' {
					p++
				}
				continue
			}
			if sep == ']' {
				p++
				if p+2 < n && src[p] == ',' && src[p+1] == '[' {
					i = p + 1
					break
				}
				return p, true
			}
			return i, false
		}
	}
	return i, false
}

func skipWS(src []byte, i int) int {
	if i < len(src) && src[i] <= ' ' {
		return skipWSSlow(src, i)
	}
	return i
}

func loadU64LEPtr(base unsafe.Pointer, i int) uint64 {
	//nolint:gosec // caller bounds 0 <= i && i+8 <= len(src); binary.LittleEndian preserves endian portability
	b := (*[8]byte)(unsafe.Add(base, i))
	return binary.LittleEndian.Uint64(b[:])
}

func skipWSSlowSWAR(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	sp := swarSpace8
	for i < n {
		b := src[i]
		if b == '\n' || b == '\r' || b == '\t' {
			i++
			if i >= n || src[i] > ' ' {
				return i
			}
			b = src[i]
			if b != ' ' {
				continue
			}
		}
		if b == ' ' {
			for i+16 <= n {
				d0 := loadU64LEPtr(base, i) ^ sp
				d1 := loadU64LEPtr(base, i+8) ^ sp
				if d0|d1 != 0 {
					if d0 != 0 {
						i += bits.TrailingZeros64(d0) >> 3
					} else {
						i += 8 + (bits.TrailingZeros64(d1) >> 3)
					}
					goto afterSpaces
				}
				i += 16
			}
			for i+8 <= n {
				diff := loadU64LEPtr(base, i) ^ sp
				if diff != 0 {
					i += bits.TrailingZeros64(diff) >> 3
					goto afterSpaces
				}
				i += 8
			}
			for i < n && src[i] == ' ' {
				i++
			}
		afterSpaces:
			if i >= n || src[i] > ' ' {
				return i
			}
			continue
		}
		return i
	}
	return i
}

func scanDigits(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c30 := swarZero8
	c06 := swarSix8
	cF0 := swarHiNib8
	for i+8 <= n {
		d := loadU64LEPtr(base, i) ^ c30
		// Every byte is '0'..'9' iff d is 0..9, i.e., neither d nor d+6 sets any high nibble bit.
		bad := (d | (d + c06)) & cF0
		if bad != 0 {
			return i + (bits.TrailingZeros64(bad) >> 3)
		}
		i += 8
	}
	for i < n && src[i]-'0' <= 9 {
		i++
	}
	return i
}

func scanValidStringOrEOFSWAR(src []byte, i int) (int, strScanKind) {
	n := len(src)
	i++
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c01 := swarOne8
	c80 := swarHigh8

	for {
		// Hierarchical 16B+16B SWAR loop with branchless word selection and
		// bounds-check-free 64-bit BSF draining (zero IMUL tax on short strings).
		for i+16 <= n {
			w0 := loadU64LEPtr(base, i)
			w1 := loadU64LEPtr(base, i+8)
			r0 := (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01)
			r1 := (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01)
			if (r0|r1)&c80 == 0 {
				i += 16
				if i+16 > n {
					break
				}
				w0 = loadU64LEPtr(base, i)
				w1 = loadU64LEPtr(base, i+8)
				r0 = (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01)
				r1 = (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01)
				if (r0|r1)&c80 == 0 {
					i += 16
					continue
				}
			}

			//nolint:gosec // bounded by i+16 <= n; alignment of [16]byte is 1
			win := (*[16]byte)(unsafe.Add(base, i))
			b0 := ((r0 & c80) * swarPackMul) >> 56
			b1 := ((r1 & c80) * swarPackMul) >> 56
			mask := uint32(b0 | (b1 << 8))

			for mask != 0 {
				tz := bits.TrailingZeros32(mask)
				b := win[tz&15]
				if b == '"' {
					return i + tz + 1, strClosed
				}
				if b == '\\' {
					if tz <= 13 {
						if extraFlags[win[(tz+1)&15]]&flagValidEscape != 0 {
							mask &= ^uint32(0) << uint(tz+2)
							continue
						}
					} else if tz == 14 {
						if extraFlags[win[15]]&flagValidEscape != 0 {
							break
						}
					} else if i+16 < n && extraFlags[src[i+16]]&flagValidEscape != 0 {
						i += 17
						goto nextChunk
					}
					i += tz
					goto handleSpecial
				}
				if b >= 0xC2 && b <= 0xDF {
					if tz <= 13 {
						if win[(tz+1)&15]&0xC0 == 0x80 {
							mask &= ^uint32(0) << uint(tz+2)
							continue
						}
					} else if tz == 14 {
						if win[15]&0xC0 == 0x80 {
							break
						}
					} else if i+16 < n && src[i+16]&0xC0 == 0x80 {
						i += 17
						goto nextChunk
					}
					i += tz
					goto handleSpecial
				}
				// Borrow false positive after \" or \\ on safe ASCII (e.g. \"# or \\]).
				if b >= 0x20 && b < 0x80 {
					mask &= mask - 1
					continue
				}
				i += tz
				goto handleSpecial
			}
			i += 16
		nextChunk:
		}
		for i+8 <= n {
			w := loadU64LEPtr(base, i)
			bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01)) & c80
			if bad != 0 {
				i += bits.TrailingZeros64(bad) >> 3
				goto handleSpecial
			}
			i += 8
		}
		for i < n && extraFlags[src[i]]&flagSafeDoubleStr != 0 {
			i++
		}
		if i >= n {
			return n, strTruncated
		}
	handleSpecial:
		b := src[i]
		if b == '"' {
			return i + 1, strClosed
		}
		if b == '\\' {
			bsPos := i
			i++
			if i >= n {
				return bsPos, strTruncated
			}
			esc := src[i]
			if extraFlags[esc]&flagValidEscape != 0 {
				i++
				continue
			}
			if esc == 'u' {
				if i+4 < n {
					if charFlags[src[i+1]]&flagHex == 0 ||
						charFlags[src[i+2]]&flagHex == 0 ||
						charFlags[src[i+3]]&flagHex == 0 ||
						charFlags[src[i+4]]&flagHex == 0 {
						return -1, strInvalid
					}
					i += 5
					continue
				}
				for j := i + 1; j < n; j++ {
					if charFlags[src[j]]&flagHex == 0 {
						return -1, strInvalid
					}
				}
				return bsPos, strTruncated
			}
			return -1, strInvalid
		}
		if b < 0x20 {
			return -1, strInvalid
		}
		// Fast 6-byte SWAR loop for consecutive 3-byte UTF-8 (0xE1..0xEC: CJK/Hiragana/Katakana/Hangul).
		if b-0xE1 <= 0x0B {
			for i+8 <= n {
				w := loadU64LEPtr(base, i)
				if byte(w)-0xE1 <= 0x0B && byte(w>>24)-0xE1 <= 0x0B &&
					w&0x0000c0c000c0c000 == 0x0000808000808000 {
					i += 6
					continue
				}
				break
			}
			if i >= n {
				return n, strTruncated
			}
			b = src[i]
			if b < 0x80 {
				continue
			}
		}
		// Inline UTF-8 run loop keeps scanValidStringOrEOFSWAR a NOSPLIT leaf function.
		for {
			if b >= 0xC2 && b <= 0xDF {
				if i+1 >= n || src[i+1]&0xC0 != 0x80 {
					return -1, strInvalid
				}
				i += 2
			} else if b >= 0xE0 && b <= 0xEF {
				if i+2 >= n {
					return -1, strInvalid
				}
				b1, b2 := src[i+1], src[i+2]
				switch b {
				case 0xE0:
					if b1 < 0xA0 || b1 > 0xBF || b2&0xC0 != 0x80 {
						return -1, strInvalid
					}
				case 0xED:
					if b1 < 0x80 || b1 > 0x9F || b2&0xC0 != 0x80 {
						return -1, strInvalid
					}
				default:
					if (b1^0x80)|(b2^0x80) >= 0x40 {
						return -1, strInvalid
					}
				}
				i += 3
			} else if b >= 0xF0 && b <= 0xF4 {
				if i+3 >= n || (src[i+2]^0x80)|(src[i+3]^0x80) >= 0x40 {
					return -1, strInvalid
				}
				b1 := src[i+1]
				switch b {
				case 0xF0:
					if b1 < 0x90 || b1 > 0xBF {
						return -1, strInvalid
					}
				case 0xF4:
					if b1 < 0x80 || b1 > 0x8F {
						return -1, strInvalid
					}
				default:
					if b1&0xC0 != 0x80 {
						return -1, strInvalid
					}
				}
				i += 4
			} else {
				return -1, strInvalid
			}
			if i >= n {
				return n, strTruncated
			}
			b = src[i]
			if b < 0x80 {
				break
			}
		}
	}
}

func scanSingleStringFastSWAR(src []byte, i int) int {
	n := len(src)
	i++
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c27 := swarTick8
	c01 := swarOne8
	c80 := swarHigh8

	for {
		for i+16 <= n {
			w0 := loadU64LEPtr(base, i)
			w1 := loadU64LEPtr(base, i+8)
			r0 := (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01) | ((w0 ^ c27) - c01)
			r1 := (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01) | ((w1 ^ c27) - c01)
			if (r0|r1)&c80 == 0 {
				i += 16
				if i+16 > n {
					break
				}
				w0 = loadU64LEPtr(base, i)
				w1 = loadU64LEPtr(base, i+8)
				r0 = (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01) | ((w0 ^ c27) - c01)
				r1 = (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01) | ((w1 ^ c27) - c01)
				if (r0|r1)&c80 == 0 {
					i += 16
					continue
				}
			}

			//nolint:gosec // bounded by i+16 <= n; alignment of [16]byte is 1
			win := (*[16]byte)(unsafe.Add(base, i))
			b0 := ((r0 & c80) * swarPackMul) >> 56
			b1 := ((r1 & c80) * swarPackMul) >> 56
			mask := uint32(b0 | (b1 << 8))

			for mask != 0 {
				tz := bits.TrailingZeros32(mask)
				b := win[tz&15]
				if b == '\'' {
					return i + tz
				}
				if b == '\\' {
					if tz <= 13 {
						if extraFlags[win[(tz+1)&15]]&flagValidEscape != 0 {
							mask &= ^uint32(0) << uint(tz+2)
							continue
						}
					} else if tz == 14 {
						if extraFlags[win[15]]&flagValidEscape != 0 {
							break
						}
					} else if i+16 < n && extraFlags[src[i+16]]&flagValidEscape != 0 {
						i += 17
						goto nextChunk
					}
					i += tz
					goto handleSpecial
				}
				if b >= 0xC2 && b <= 0xDF {
					if tz <= 13 {
						if win[(tz+1)&15]&0xC0 == 0x80 {
							mask &= ^uint32(0) << uint(tz+2)
							continue
						}
					} else if tz == 14 {
						if win[15]&0xC0 == 0x80 {
							break
						}
					} else if i+16 < n && src[i+16]&0xC0 == 0x80 {
						i += 17
						goto nextChunk
					}
					i += tz
					goto handleSpecial
				}
				if b >= 0x20 && b < 0x80 && b != '"' {
					mask &= mask - 1
					continue
				}
				i += tz
				goto handleSpecial
			}
			i += 16
		nextChunk:
		}
		for i+8 <= n {
			w := loadU64LEPtr(base, i)
			bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01) | ((w ^ c27) - c01)) & c80
			if bad != 0 {
				i += bits.TrailingZeros64(bad) >> 3
				goto handleSpecial
			}
			i += 8
		}
		for i < n && extraFlags[src[i]]&flagSafeSingleStr != 0 {
			i++
		}
		if i >= n {
			return -1
		}
	handleSpecial:
		b := src[i]
		if b == '\'' {
			return i
		}
		if b == '\\' {
			if i+1 >= n {
				return -1
			}
			next := src[i+1]
			if extraFlags[next]&flagValidEscape != 0 {
				i += 2
				continue
			}
			if next == 'u' && i+5 < n &&
				charFlags[src[i+2]]&flagHex != 0 &&
				charFlags[src[i+3]]&flagHex != 0 &&
				charFlags[src[i+4]]&flagHex != 0 &&
				charFlags[src[i+5]]&flagHex != 0 {
				i += 6
				continue
			}
			return -1
		}
		if b < 0x80 {
			return -1
		}
		for {
			if b >= 0xC2 && b <= 0xDF {
				if i+1 >= n || src[i+1]&0xC0 != 0x80 {
					return -1
				}
				i += 2
			} else if b >= 0xE0 && b <= 0xEF {
				if i+2 >= n {
					return -1
				}
				b1, b2 := src[i+1], src[i+2]
				switch b {
				case 0xE0:
					if b1 < 0xA0 || b1 > 0xBF || b2&0xC0 != 0x80 {
						return -1
					}
				case 0xED:
					if b1 < 0x80 || b1 > 0x9F || b2&0xC0 != 0x80 {
						return -1
					}
				default:
					if (b1^0x80)|(b2^0x80) >= 0x40 {
						return -1
					}
				}
				i += 3
			} else if b >= 0xF0 && b <= 0xF4 {
				if i+3 >= n || (src[i+2]^0x80)|(src[i+3]^0x80) >= 0x40 {
					return -1
				}
				b1 := src[i+1]
				switch b {
				case 0xF0:
					if b1 < 0x90 || b1 > 0xBF {
						return -1
					}
				case 0xF4:
					if b1 < 0x80 || b1 > 0x8F {
						return -1
					}
				default:
					if b1&0xC0 != 0x80 {
						return -1
					}
				}
				i += 4
			} else {
				return -1
			}
			if i >= n {
				return -1
			}
			b = src[i]
			if b < 0x80 {
				break
			}
		}
	}
}

func scanSafeDoubleASCIISWAR(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c01 := swarOne8
	c80 := swarHigh8
	for i+16 <= n {
		w0 := loadU64LEPtr(base, i)
		w1 := loadU64LEPtr(base, i+8)
		r0 := (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01)
		r1 := (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01)
		if (r0|r1)&c80 != 0 {
			if bad := r0 & c80; bad != 0 {
				return i + (bits.TrailingZeros64(bad) >> 3)
			}
			return i + 8 + (bits.TrailingZeros64(r1&c80) >> 3)
		}
		i += 16
	}
	for i+8 <= n {
		w := loadU64LEPtr(base, i)
		bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01)) & c80
		if bad != 0 {
			return i + (bits.TrailingZeros64(bad) >> 3)
		}
		i += 8
	}
	for i < n && extraFlags[src[i]]&flagSafeDoubleStr != 0 {
		i++
	}
	return i
}

func scanSafeSingleASCIISWAR(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c27 := swarTick8
	c01 := swarOne8
	c80 := swarHigh8
	for i+16 <= n {
		w0 := loadU64LEPtr(base, i)
		w1 := loadU64LEPtr(base, i+8)
		r0 := (w0 - c20) | w0 | ((w0 ^ c22) - c01) | ((w0 ^ c5c) - c01) | ((w0 ^ c27) - c01)
		r1 := (w1 - c20) | w1 | ((w1 ^ c22) - c01) | ((w1 ^ c5c) - c01) | ((w1 ^ c27) - c01)
		if (r0|r1)&c80 != 0 {
			if bad := r0 & c80; bad != 0 {
				return i + (bits.TrailingZeros64(bad) >> 3)
			}
			return i + 8 + (bits.TrailingZeros64(r1&c80) >> 3)
		}
		i += 16
	}
	for i+8 <= n {
		w := loadU64LEPtr(base, i)
		bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01) | ((w ^ c27) - c01)) & c80
		if bad != 0 {
			return i + (bits.TrailingZeros64(bad) >> 3)
		}
		i += 8
	}
	for i < n && extraFlags[src[i]]&flagSafeSingleStr != 0 {
		i++
	}
	return i
}
