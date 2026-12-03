//go:build amd64 && goexperiment.simd

package jsonmend

import (
	"math/bits"
	"simd/archsimd"
	"unsafe"
)

const (
	simdMinLen = 64

	evenBits uint64 = 0x5555555555555555
	oddBits  uint64 = 0xAAAAAAAAAAAAAAAA
)

// Parser states for Stage 2 structural bitmask execution.
// Note: stAfterArrVal + 0 == stAfterArrVal (container bit 0 = array) and
// stAfterArrVal + 1 == stAfterObjVal (container bit 1 = object).
const (
	stVal uint8 = iota
	stArrFirst
	stObjFirst
	stObjKey
	stObjColon
	stAfterArrVal
	stAfterObjVal
	stDone
)

var (
	// Langdale-Lemire two-nibble LUTs for VPSHUFB (PermuteOrZeroGrouped).
	// Whitespace: ' ' (0x01), '\t'|'\n'|'\r' (0x02) -> cls in {1, 2}.
	// Operators:  ',' (0x04), ':' (0x08), '['|']'|'{'|'}' (0x10) -> cls in {4, 8, 16}.
	vecLutLow = [32]int8{
		0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0x02, 0x0A, 0x10, 0x04, 0x12, 0, 0,
		0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0x02, 0x0A, 0x10, 0x04, 0x12, 0, 0,
	}
	vecLutHigh = [32]int8{
		0x02, 0, 0x05, 0x08, 0, 0x10, 0, 0x10, 0, 0, 0, 0, 0, 0, 0, 0,
		0x02, 0, 0x05, 0x08, 0, 0x10, 0, 0x10, 0, 0, 0, 0, 0, 0, 0, 0,
	}
	vec0F = [32]int8{
		0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F,
		0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F,
		0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F,
		0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F, 0x0F,
	}
	vec02 = [32]int8{
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02,
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02,
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02,
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02,
	}
	vec50 = [32]int8{
		0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50,
		0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50,
		0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50,
		0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50, 0x50,
	}
	vecNeg118 = [32]int8{
		-118, -118, -118, -118, -118, -118, -118, -118,
		-118, -118, -118, -118, -118, -118, -118, -118,
		-118, -118, -118, -118, -118, -118, -118, -118,
		-118, -118, -118, -118, -118, -118, -118, -118,
	}

	scalarTerm [256]bool
)

func init() {
	scalarTerm[' '] = true
	scalarTerm['\t'] = true
	scalarTerm['\r'] = true
	scalarTerm['\n'] = true
	scalarTerm[','] = true
	scalarTerm[']'] = true
	scalarTerm['}'] = true
}

func clearArrayRangeBits(stack0, stack1 *uint64, from, to int) {
	for d := from; d < to; d++ {
		if d < 64 {
			*stack0 &^= uint64(1) << uint(d&63)
		} else if d < 128 {
			*stack1 &^= uint64(1) << uint((d-64)&63)
		}
	}
}

func recordSIMDHint(hint *resumeHint, failPos int, stack0, stack1 uint64, depth int) {
	if hint != nil && failPos >= minBulkResumeBytes && depth > 0 && depth <= 128 {
		*hint = resumeHint{
			failPos: failPos,
			stack0:  stack0,
			stack1:  stack1,
			depth:   depth,
		}
	}
}

func validFastPath(src []byte, maxDepth int) (ok, handled bool) {
	if !hasAVX2 || len(src) < simdMinLen {
		return false, false
	}
	return validAVX2(src, maxDepth)
}

func tryFastValidOrTruncatedSIMD(dst, src []byte, srcStr string, wantStr bool, maxDepth int, hint *resumeHint) ([]byte, string, fastScanStatus, bool) {
	if !hasAVX2 || len(src) < simdMinLen {
		return nil, "", fastFallback, false
	}
	return tryFastAVX2(dst, src, srcStr, wantStr, maxDepth, hint)
}

// validAVX2 validates src using a zero-spill 64-byte AVX2 two-stage engine fused with:
//   - zero-VPSHUFB string-interior + closing-quote jump (multiline prose champion),
//   - branchless 64B Keiser-Lemire UTF-8 validation (CJK/emoji champion),
//   - bit-parallel 64B VPSHUFB+VPSADBW numeric-array DFA (GeoJSON coordinate champion).
func validAVX2(src []byte, maxDepth int) (ok, handled bool) {
	n := len(src)
	//nolint:gosec // bounded by explicit n >= 64 and blockStart+64 <= n checks
	base := unsafe.Pointer(unsafe.SliceData(src))

	var (
		prevEscaped   uint64
		prevInString  uint64
		prevHigh      uint64
		prevWasScalar uint64
		stack0        uint64
		stack1        uint64
		depth         int
		numArrPos     int
	)
	utf8CheckedPos := -1
	state := stVal
	curAfterState := stDone
	blockStart := 0

loadConsts:
	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	vLutLow := archsimd.LoadInt8x32Array(&vecLutLow)
	vLutHigh := archsimd.LoadInt8x32Array(&vecLutHigh)
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	v02 := archsimd.LoadInt8x32Array(&vec02)
	vZero := v02.Xor(v02)
	v50 := archsimd.LoadInt8x32Array(&vec50)
	vNeg := archsimd.LoadInt8x32Array(&vecNeg118)

outerValidLoop:
	for blockStart+64 <= n {
		// Tight string-interior AVX2 loop: VPTEST on clean 64B blocks (0 VPMOVMSKB)
		// and unified 2-VPMOVMSKB drain for escapes/quotes/UTF-8 (3x less Port 0 pressure).
		if prevInString != 0 {
			if prevHigh != 0 {
				goto callKeiserStrValid
			}
			if prevEscaped != 0 {
				blockStart++
				prevEscaped = 0
			}
			for blockStart+64 <= n {
				//nolint:gosec // bounded by blockStart+64 <= n
				v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
				//nolint:gosec // bounded by blockStart+64 <= n
				v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))
				m0 := v0.Equal(vQ).Or(v0.Equal(vB)).Or(v20.Greater(v0))
				m1 := v1.Equal(vQ).Or(v1.Equal(vB)).Or(v20.Greater(v1))
				if m0.Or(m1).ToInt8x32().IsZero() {
					blockStart += 64
					continue
				}
				bad := (uint64(m1.ToBits()) << 32) | uint64(m0.ToBits())
				nonASCII := 0
				for bad != 0 {
					tz := bits.TrailingZeros64(bad)
					pos := blockStart + tz
					b := byteAt(base, pos)
					if b == '\\' {
						if tz < 63 {
							esc := byteAt(base, pos+1)
							if extraFlags[esc]&flagValidEscape != 0 {
								bad &^= uint64(3) << uint(tz&63)
								continue
							}
							if esc == 'u' && pos+5 < n &&
								charFlags[byteAt(base, pos+2)]&flagHex != 0 &&
								charFlags[byteAt(base, pos+3)]&flagHex != 0 &&
								charFlags[byteAt(base, pos+4)]&flagHex != 0 &&
								charFlags[byteAt(base, pos+5)]&flagHex != 0 {
								bad &^= uint64(3) << uint(tz&63)
								continue
							}
							return false, true
						}
						if pos+1 >= n {
							return false, true
						}
						esc := byteAt(base, pos+1)
						if extraFlags[esc]&flagValidEscape != 0 {
							blockStart += 65
							goto nextStrValidBlock
						}
						if esc == 'u' && pos+5 < n &&
							charFlags[byteAt(base, pos+2)]&flagHex != 0 &&
							charFlags[byteAt(base, pos+3)]&flagHex != 0 &&
							charFlags[byteAt(base, pos+4)]&flagHex != 0 &&
							charFlags[byteAt(base, pos+5)]&flagHex != 0 {
							blockStart = pos + 6
							goto nextStrValidBlock
						}
						return false, true
					}
					if b == '"' {
						prevInString = 0
						prevEscaped = 0
						prevHigh = 0
						prevWasScalar = 0
						blockStart += tz + 1
						continue outerValidLoop
					}
					if b < 0x20 {
						return false, true
					}
					nonASCII++
					if nonASCII > 8 {
						goto callKeiserStrValid
					}
					if b >= 0xC2 && b <= 0xDF {
						if tz < 63 {
							if byteAt(base, pos+1)&0xC0 == 0x80 {
								bad &^= uint64(3) << uint(tz&63)
								continue
							}
							return false, true
						}
						if pos+1 < n && byteAt(base, pos+1)&0xC0 == 0x80 {
							blockStart += 65
							goto nextStrValidBlock
						}
						return false, true
					}
					if b >= 0xE0 && b <= 0xEF && tz <= 60 {
						u := u32At(base, pos)
						if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
							bad &^= uint64(7) << uint(tz&63)
							continue
						}
						return false, true
					}
					if b >= 0xF0 && tz <= 59 {
						u := u32At(base, pos)
						hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
						if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
							bad &^= uint64(15) << uint(tz&63)
							continue
						}
						return false, true
					}
					if b < 0xC2 || b > 0xF4 {
						return false, true
					}
					goto callKeiserStrValid
				}
				blockStart += 64
			nextStrValidBlock:
			}
			break
		}

		//nolint:gosec // bounded by blockStart+64 <= n
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
		//nolint:gosec // bounded by blockStart+64 <= n
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))

		qMask := (uint64(v1.Equal(vQ).ToBits()) << 32) | uint64(v0.Equal(vQ).ToBits())
		bsMask := (uint64(v1.Equal(vB).ToBits()) << 32) | uint64(v0.Equal(vB).ToBits())
		ctrlOrNonASCII := (uint64(v20.Greater(v1).ToBits()) << 32) | uint64(v20.Greater(v0).ToBits())

		cls0 := vLutLow.PermuteOrZeroGrouped(v0).And(
			vLutHigh.PermuteOrZeroGrouped(v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		op0 := cls0.Greater(v02).ToBits()
		any0 := cls0.Greater(vZero).ToBits()
		dig0 := vNeg.Greater(v0.Add(v50)).ToBits()

		cls1 := vLutLow.PermuteOrZeroGrouped(v1).And(
			vLutHigh.PermuteOrZeroGrouped(v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		op1 := cls1.Greater(v02).ToBits()
		any1 := cls1.Greater(vZero).ToBits()
		dig1 := vNeg.Greater(v1.Add(v50)).ToBits()

		opMask := (uint64(op1) << 32) | uint64(op0)
		anyMask := (uint64(any1) << 32) | uint64(any0)
		wsMask := anyMask &^ opMask
		digitMask := (uint64(dig1) << 32) | uint64(dig0)

		var escaped, nextPrevEsc uint64
		if bsMask != 0 || prevEscaped != 0 {
			if prevEscaped == 0 && (bsMask&(bsMask<<1)) == 0 {
				escaped = bsMask << 1
				nextPrevEsc = bsMask >> 63
			} else {
				pe := bsMask &^ prevEscaped
				starts := pe &^ (pe << 1)
				evenSeries := pe + (starts & evenBits)
				oddRuns := evenSeries & pe
				escaped = ((evenSeries ^ pe) & oddBits) | ((oddRuns << 1) & evenBits) | prevEscaped
				nextPrevEsc = oddRuns >> 63
			}
		}

		unescapedQuotes := qMask &^ escaped
		var inString uint64
		if unescapedQuotes != 0 {
			x := unescapedQuotes
			x ^= x << 1
			x ^= x << 2
			x ^= x << 4
			x ^= x << 8
			x ^= x << 16
			x ^= x << 32
			inString = x
		}
		nextPrevInString := uint64(int64(inString) >> 63)

		stringBody := inString &^ unescapedQuotes
		outsideString := ^(inString | unescapedQuotes)

		if (bsMask&^stringBody)|((ctrlOrNonASCII&^wsMask)&outsideString) != 0 {
			return false, true
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= n {
					return false, true
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 >= n ||
						charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+5)]&flagHex == 0 {
						return false, true
					}
					continue
				}
				return false, true
			}
		}

		badInside := ctrlOrNonASCII & stringBody
		var nextPrevHigh uint64
		if badInside != 0 {
			if utf8CheckedPos == blockStart {
				nextPrevHigh = (badInside >> 63) & nextPrevInString
			} else {
				remBad := badInside
				for k := 0; k < 8 && remBad != 0; k++ {
					tz := bits.TrailingZeros64(remBad)
					b := byteAt(base, blockStart+tz)
					if b >= 0xC2 && b <= 0xDF && tz <= 62 && (stringBody&(uint64(2)<<uint(tz&63))) != 0 && byteAt(base, blockStart+tz+1)&0xC0 == 0x80 {
						remBad &^= uint64(3) << uint(tz&63)
						continue
					}
					if b >= 0xE0 && b <= 0xEF && tz <= 60 && (stringBody&(uint64(6)<<uint(tz&63))) == (uint64(6)<<uint(tz&63)) {
						u := u32At(base, blockStart+tz)
						if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
							remBad &^= uint64(7) << uint(tz&63)
							continue
						}
					}
					if b >= 0xF0 && tz <= 59 && (stringBody&(uint64(14)<<uint(tz&63))) == (uint64(14)<<uint(tz&63)) {
						u := u32At(base, blockStart+tz)
						hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
						if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
							remBad &^= uint64(15) << uint(tz&63)
							continue
						}
					}
					break
				}
				if remBad != 0 {
					for m := badInside; m != 0; m &= m - 1 {
						if byteAt(base, blockStart+bits.TrailingZeros64(m)) < 0x20 {
							return false, true
						}
					}
					goto callStage1UTF8Valid
				}
			}
		}

		prevEscaped = nextPrevEsc
		prevInString = nextPrevInString
		prevHigh = nextPrevHigh

		quoteOpen := inString & unescapedQuotes
		pseudo := outsideString &^ anyMask
		scalarStart := pseudo &^ ((pseudo << 1) | prevWasScalar)
		prevWasScalar = pseudo >> 63

		tokens := (opMask & outsideString) | quoteOpen | scalarStart
		for tokens != 0 {
			tz := bits.TrailingZeros64(tokens)
			tokens &= tokens - 1
			pos := blockStart + tz
			b := byteAt(base, pos)

			switch state {
			case stAfterArrVal:
				if b == ',' {
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValValid
				}
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stAfterObjVal:
				if b == ',' {
					if tokens == 0 {
						state = stObjKey
						continue
					}
					tz2 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz2) != '"' {
						return false, true
					}
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return false, true
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValValid
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stObjKey:
				if b != '"' {
					return false, true
				}
				if tokens == 0 {
					state = stObjColon
					continue
				}
				tz3 := bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				if byteAt(base, blockStart+tz3) != ':' {
					return false, true
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValValid

			case stObjColon:
				if b != ':' {
					return false, true
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValValid

			case stObjFirst:
				if b == '"' {
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return false, true
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValValid
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stArrFirst:
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}

			case stVal:

			default: // stDone
				return false, true
			}

		handleValValid:
			if b == '"' {
				state = curAfterState
				continue
			}
			if b-'0' <= 9 || b == '-' {
				r := tz
				nb := b
				if nb == '-' {
					r++
					if r >= 64 {
						p := blockStart + 64
						if p >= n {
							return false, true
						}
						nb = byteAt(base, p)
						if nb != '0' && nb-'1' > 8 {
							return false, true
						}
						goto numAfterIntValid
					}
					nb = byteAt(base, blockStart+r)
				}
				if nb == '0' {
					r++
				} else if nb-'1' <= 8 {
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
				} else {
					return false, true
				}
				if r >= 64 {
					goto numAfterIntValid
				}
				if byteAt(base, blockStart+r) == '.' {
					r++
					if r >= 64 {
						goto numAfterDotValid
					}
					if digitMask&(uint64(1)<<uint(r&63)) == 0 {
						return false, true
					}
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					if r >= 64 {
						goto numFracTailValid
					}
				}
				if (byteAt(base, blockStart+r) | 0x20) == 'e' {
					goto numExpValid
				}
				if pseudo&(uint64(1)<<uint(r&63)) != 0 {
					return false, true
				}
				state = curAfterState
				continue

			numAfterIntValid:
				{
					p := blockStart + 64
					if b == '-' && tz == 63 {
						if byteAt(base, p) == '0' {
							p++
						} else {
							p++
							for p < n && byteAt(base, p)-'0' <= 9 {
								p++
							}
						}
					} else if nb != '0' {
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && byteAt(base, p) == '.' {
						p++
						if p >= n || byteAt(base, p)-'0' > 9 {
							return false, true
						}
						p++
						for p+8 <= n {
							w := u64At(base, p)
							d := w ^ 0x3030303030303030
							bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
							if bad != 0 {
								p += bits.TrailingZeros64(bad) >> 3
								goto numAfterFrac1Valid
							}
							p += 8
						}
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					numAfterFrac1Valid:
					}
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n || byteAt(base, p)-'0' > 9 {
							return false, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						return false, true
					}
					state = curAfterState
					continue
				}

			numAfterDotValid:
				{
					p := blockStart + 64
					if p >= n || byteAt(base, p)-'0' > 9 {
						return false, true
					}
					p++
					for p+8 <= n {
						w := u64At(base, p)
						d := w ^ 0x3030303030303030
						bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
						if bad != 0 {
							p += bits.TrailingZeros64(bad) >> 3
							goto numAfterFrac2Valid
						}
						p += 8
					}
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
				numAfterFrac2Valid:
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n || byteAt(base, p)-'0' > 9 {
							return false, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						return false, true
					}
					state = curAfterState
					continue
				}

			numFracTailValid:
				{
					p := blockStart + 64
					for p+8 <= n {
						w := u64At(base, p)
						d := w ^ 0x3030303030303030
						bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
						if bad != 0 {
							p += bits.TrailingZeros64(bad) >> 3
							goto numAfterFrac3Valid
						}
						p += 8
					}
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
				numAfterFrac3Valid:
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n || byteAt(base, p)-'0' > 9 {
							return false, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						return false, true
					}
					state = curAfterState
					continue
				}

			numExpValid:
				{
					p := blockStart + r + 1
					if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
						p++
					}
					if p >= n || byteAt(base, p)-'0' > 9 {
						return false, true
					}
					p++
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						return false, true
					}
					state = curAfterState
					continue
				}
			}

			switch b {
			case '{':
				if depth >= maxDepth {
					return false, true
				}
				if depth >= 128 {
					return false, false
				}
				if depth < 64 {
					stack0 |= uint64(1) << uint(depth&63)
				} else {
					stack1 |= uint64(1) << uint((depth-64)&63)
				}
				depth++
				curAfterState = stAfterObjVal
				state = stObjFirst
			case '[':
				if depth >= maxDepth {
					return false, true
				}
				if depth >= 128 {
					return false, false
				}
				if depth < 64 {
					stack0 &^= uint64(1) << uint(depth&63)
				} else {
					stack1 &^= uint64(1) << uint((depth-64)&63)
				}
				depth++
				curAfterState = stAfterArrVal
				state = stArrFirst
				if pos+65 <= n {
					nb := byteAt(base, pos+1)
					if nb == '-' || nb-'0' <= 9 {
						numArrPos = pos + 1
						goto callNumArrValid
					}
					if nb == '[' || nb <= ' ' {
						p2 := pos + 1
						for p2 < pos+8 && (byteAt(base, p2) == '[' || byteAt(base, p2) <= ' ') {
							p2++
						}
						if b2 := byteAt(base, p2); b2 == '-' || b2-'0' <= 9 || b2 == '[' {
							numArrPos = pos + 1
							goto callNumArrValid
						}
					}
				}
			case 't':
				if pos+4 > n || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
					return false, true
				}
				state = curAfterState
			case 'f':
				if pos+5 > n || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < n && !scalarTerm[byteAt(base, pos+5)]) {
					return false, true
				}
				state = curAfterState
			case 'n':
				if pos+4 > n || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
					return false, true
				}
				state = curAfterState
			default:
				return false, true
			}
		}

		blockStart += 64
	}

	// Inlined <64B tail reuses YMM constants already pinned in registers.
	if blockStart < n {
		rem := n - blockStart
		shift := uint((64 - rem) & 63)
		validMask := (uint64(1) << uint(rem&63)) - 1

		//nolint:gosec // overlapping read from [n-64, n) strictly in-bounds since n >= 64
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, n-64)))
		//nolint:gosec // overlapping read from [n-32, n) strictly in-bounds since n >= 64
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, n-32)))

		qMask := ((uint64(v1.Equal(vQ).ToBits()) << 32) | uint64(v0.Equal(vQ).ToBits())) >> shift
		bsMask := ((uint64(v1.Equal(vB).ToBits()) << 32) | uint64(v0.Equal(vB).ToBits())) >> shift
		ctrlOrNonASCII := ((uint64(v20.Greater(v1).ToBits()) << 32) | uint64(v20.Greater(v0).ToBits())) >> shift

		cls0 := vLutLow.PermuteOrZeroGrouped(v0).And(
			vLutHigh.PermuteOrZeroGrouped(v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		cls1 := vLutLow.PermuteOrZeroGrouped(v1).And(
			vLutHigh.PermuteOrZeroGrouped(v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))

		opMask := ((uint64(cls1.Greater(v02).ToBits()) << 32) | uint64(cls0.Greater(v02).ToBits())) >> shift
		anyMask := ((uint64(cls1.Greater(vZero).ToBits()) << 32) | uint64(cls0.Greater(vZero).ToBits())) >> shift
		wsMask := anyMask &^ opMask
		digitMask := ((uint64(vNeg.Greater(v1.Add(v50)).ToBits()) << 32) | uint64(vNeg.Greater(v0.Add(v50)).ToBits())) >> shift

		var escaped uint64
		if bsMask != 0 || prevEscaped != 0 {
			pe := bsMask &^ prevEscaped
			starts := pe &^ (pe << 1)
			evenSeries := pe + (starts & evenBits)
			oddRuns := evenSeries & pe
			escaped = (((evenSeries ^ pe) & oddBits) | ((oddRuns << 1) & evenBits) | prevEscaped) & validMask
		}

		unescapedQuotes := qMask &^ escaped
		rawInString := prevInString
		if unescapedQuotes != 0 {
			x := unescapedQuotes
			x ^= x << 1
			x ^= x << 2
			x ^= x << 4
			x ^= x << 8
			x ^= x << 16
			x ^= x << 32
			rawInString = x ^ prevInString
		}
		prevInString = (rawInString >> uint((rem-1)&63)) & 1

		inString := rawInString & validMask
		stringBody := inString &^ unescapedQuotes
		outsideString := validMask &^ (inString | unescapedQuotes)

		if (bsMask&^stringBody)|((ctrlOrNonASCII&^wsMask)&outsideString) != 0 {
			return false, true
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= n {
					return false, true
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 >= n ||
						charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+5)]&flagHex == 0 {
						return false, true
					}
					continue
				}
				return false, true
			}
		}

		badInside := ctrlOrNonASCII & stringBody
		if prevHigh != 0 {
			p := blockStart - 1
			for k := 0; k < 3 && p > 0 && byteAt(base, p)&0xC0 == 0x80; k++ {
				p--
			}
			if p > 0 && byteAt(base, p-1) >= 0x80 && byteAt(base, p)&0xC0 == 0x80 {
				p--
			}
			endP := validateOneUTF8Rune(src, p, n)
			if endP < blockStart {
				return false, true
			}
			if endP > blockStart {
				if (stringBody & ((uint64(1) << uint((endP-blockStart)&63)) - 1)) != ((uint64(1) << uint((endP-blockStart)&63)) - 1) {
					return false, true
				}
				badInside &^= (uint64(1) << uint((endP-blockStart)&63)) - 1
			}
		}
		if badInside != 0 {
			for badInside != 0 {
				tz := bits.TrailingZeros64(badInside)
				pos := blockStart + tz
				b := byteAt(base, pos)
				if b < 0x80 {
					return false, true
				}
				for {
					next := validateOneUTF8Rune(src, pos, n)
					if next < 0 {
						return false, true
					}
					// Verify all continuation bytes stayed inside stringBody.
					for cPos := pos + 1; cPos < next; cPos++ {
						if byteAt(base, cPos) == '"' {
							return false, true
						}
					}
					pos = next
					if pos >= n {
						goto afterUTF8TailValid
					}
					b = byteAt(base, pos)
					if b < 0x80 {
						break
					}
				}
				badInside &= ^uint64(0) << uint((pos-blockStart)&63)
			}
		afterUTF8TailValid:
		}

		quoteOpen := inString & unescapedQuotes
		pseudo := outsideString &^ anyMask
		scalarStart := pseudo &^ ((pseudo << 1) | prevWasScalar)

		tokens := (opMask & outsideString) | quoteOpen | scalarStart
		for tokens != 0 {
			tz := bits.TrailingZeros64(tokens)
			tokens &= tokens - 1
			pos := blockStart + tz
			b := byteAt(base, pos)

			switch state {
			case stAfterArrVal:
				if b == ',' {
					state = stVal
					continue
				}
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stAfterObjVal:
				if b == ',' {
					state = stObjKey
					continue
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stObjKey:
				if b != '"' {
					return false, true
				}
				state = stObjColon
				continue

			case stObjColon:
				if b != ':' {
					return false, true
				}
				state = stVal
				continue

			case stObjFirst:
				if b == '"' {
					state = stObjColon
					continue
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				return false, true

			case stArrFirst:
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				fallthrough

			case stVal:
				if b == '"' {
					state = curAfterState
					continue
				}
				if b-'0' <= 9 || b == '-' {
					r := tz
					nb := b
					if nb == '-' {
						r++
						if r >= rem {
							return false, true
						}
						nb = byteAt(base, blockStart+r)
					}
					if nb == '0' {
						r++
					} else if nb-'1' <= 8 {
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					} else {
						return false, true
					}
					if r < rem && byteAt(base, blockStart+r) == '.' {
						r++
						if r >= rem || digitMask&(uint64(1)<<uint(r&63)) == 0 {
							return false, true
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && (byteAt(base, blockStart+r)|0x20) == 'e' {
						r++
						if r < rem && (byteAt(base, blockStart+r) == '+' || byteAt(base, blockStart+r) == '-') {
							r++
						}
						if r >= rem || digitMask&(uint64(1)<<uint(r&63)) == 0 {
							return false, true
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && pseudo&(uint64(1)<<uint(r&63)) != 0 {
						return false, true
					}
					state = curAfterState
					continue
				}
				switch b {
				case '{':
					if depth >= maxDepth {
						return false, true
					}
					if depth >= 128 {
						return false, false
					}
					if depth < 64 {
						stack0 |= uint64(1) << uint(depth&63)
					} else {
						stack1 |= uint64(1) << uint((depth-64)&63)
					}
					depth++
					curAfterState = stAfterObjVal
					state = stObjFirst
				case '[':
					if depth >= maxDepth {
						return false, true
					}
					if depth >= 128 {
						return false, false
					}
					if depth < 64 {
						stack0 &^= uint64(1) << uint(depth&63)
					} else {
						stack1 &^= uint64(1) << uint((depth-64)&63)
					}
					depth++
					curAfterState = stAfterArrVal
					state = stArrFirst
				case 't':
					if pos+4 > n || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
						return false, true
					}
					state = curAfterState
				case 'f':
					if pos+5 > n || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < n && !scalarTerm[byteAt(base, pos+5)]) {
						return false, true
					}
					state = curAfterState
				case 'n':
					if pos+4 > n || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
						return false, true
					}
					state = curAfterState
				default:
					return false, true
				}

			default:
				return false, true
			}
		}
	}

	return prevInString == 0 && state == stDone, true

callKeiserStrValid:
	{
		endPos, kind := scanStringBodyKeiserAVX2(src, 1, blockStart, prevEscaped, prevHigh)
		if kind != strClosed {
			return false, true
		}
		prevInString = 0
		prevEscaped = 0
		prevHigh = 0
		prevWasScalar = 0
		blockStart = endPos
		goto loadConsts
	}

callStage1UTF8Valid:
	{
		if !validateUTF8Keiser64(base, blockStart, 0) {
			return false, true
		}
		utf8CheckedPos = blockStart
		goto loadConsts
	}

callNumArrValid:
	{
		endPos, endDepth, _, st := scanNumberArrayFast(src, numArrPos, depth, maxDepth, false)
		switch st {
		case numArrClosed:
			depth = endDepth
			if depth == 0 {
				curAfterState = stDone
				state = stDone
			} else if d := depth - 1; d < 64 {
				curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
				state = curAfterState
			} else {
				curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
				state = curAfterState
			}
			prevInString = 0
			prevEscaped = 0
			prevHigh = 0
			prevWasScalar = 0
			blockStart = endPos
			goto loadConsts
		case numArrNeedValue:
			if endDepth > 128 {
				return false, false
			}
			clearArrayRangeBits(&stack0, &stack1, depth, endDepth)
			depth = endDepth
			curAfterState = stAfterArrVal
			state = stVal
			prevInString = 0
			prevEscaped = 0
			prevHigh = 0
			prevWasScalar = 0
			blockStart = endPos
			goto loadConsts
		default:
			return false, true
		}
	}
}

// tryFastAVX2 runs the zero-spill 64B AVX2 engine for Repair / AppendRepair,
// handling valid JSON, mid-stream truncations (with concatstring2 zero-zeroing for strings),
// valid NDJSON, and recording exact resumeHint positions for bulk-prefix commit on fallback.
func tryFastAVX2(dst, src []byte, srcStr string, wantStr bool, maxDepth int, hint *resumeHint) ([]byte, string, fastScanStatus, bool) {
	n := len(src)
	//nolint:gosec // bounded by explicit n >= 64 and blockStart+64 <= n checks
	base := unsafe.Pointer(unsafe.SliceData(src))

	var (
		prevEscaped      uint64
		prevInString     uint64
		prevHigh         uint64
		prevWasScalar    uint64
		stack0           uint64
		stack1           uint64
		depth            int
		maxObservedDepth int
		lastQuotePos     int
		lastStrIsKey     bool
		numArrPos        int
	)
	utf8CheckedPos := -1
	truncStrEnd := n
	state := stVal
	curAfterState := stDone
	blockStart := 0

loadConsts:
	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	vLutLow := archsimd.LoadInt8x32Array(&vecLutLow)
	vLutHigh := archsimd.LoadInt8x32Array(&vecLutHigh)
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	v02 := archsimd.LoadInt8x32Array(&vec02)
	vZero := v02.Xor(v02)
	v50 := archsimd.LoadInt8x32Array(&vec50)
	vNeg := archsimd.LoadInt8x32Array(&vecNeg118)

outerFastLoop:
	for blockStart+64 <= n {
		// Tight string-interior AVX2 loop: VPTEST on clean 64B blocks (0 VPMOVMSKB)
		// and unified 2-VPMOVMSKB drain for escapes/quotes/UTF-8 (3x less Port 0 pressure).
		if prevInString != 0 {
			if prevHigh != 0 {
				goto callKeiserStrFast
			}
			if prevEscaped != 0 {
				blockStart++
				prevEscaped = 0
			}
			for blockStart+64 <= n {
				//nolint:gosec // bounded by blockStart+64 <= n
				v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
				//nolint:gosec // bounded by blockStart+64 <= n
				v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))
				m0 := v0.Equal(vQ).Or(v0.Equal(vB)).Or(v20.Greater(v0))
				m1 := v1.Equal(vQ).Or(v1.Equal(vB)).Or(v20.Greater(v1))
				if m0.Or(m1).ToInt8x32().IsZero() {
					blockStart += 64
					continue
				}
				bad := (uint64(m1.ToBits()) << 32) | uint64(m0.ToBits())
				nonASCII := 0
				for bad != 0 {
					tz := bits.TrailingZeros64(bad)
					pos := blockStart + tz
					b := byteAt(base, pos)
					if b == '\\' {
						if tz < 63 {
							esc := byteAt(base, pos+1)
							if extraFlags[esc]&flagValidEscape != 0 {
								bad &^= uint64(3) << uint(tz&63)
								continue
							}
							if esc == 'u' {
								if pos+5 < n {
									if charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
										charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
										charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
										charFlags[byteAt(base, pos+5)]&flagHex == 0 {
										recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
										return nil, "", fastFallback, true
									}
									bad &^= uint64(3) << uint(tz&63)
									continue
								}
								for j := pos + 2; j < n; j++ {
									if charFlags[byteAt(base, j)]&flagHex == 0 {
										recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
										return nil, "", fastFallback, true
									}
								}
								truncStrEnd = pos
								goto finishFastEOF
							}
							recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						if pos+1 >= n {
							truncStrEnd = pos
							goto finishFastEOF
						}
						esc := byteAt(base, pos+1)
						if extraFlags[esc]&flagValidEscape != 0 {
							blockStart += 65
							goto nextStrFastBlock
						}
						if esc == 'u' {
							if pos+5 < n {
								if charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
									charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
									charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
									charFlags[byteAt(base, pos+5)]&flagHex == 0 {
									recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
									return nil, "", fastFallback, true
								}
								blockStart = pos + 6
								goto nextStrFastBlock
							}
							for j := pos + 2; j < n; j++ {
								if charFlags[byteAt(base, j)]&flagHex == 0 {
									recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
									return nil, "", fastFallback, true
								}
							}
							truncStrEnd = pos
							goto finishFastEOF
						}
						recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					if b == '"' {
						prevInString = 0
						prevEscaped = 0
						prevHigh = 0
						prevWasScalar = 0
						truncStrEnd = n
						blockStart += tz + 1
						continue outerFastLoop
					}
					if b < 0x20 {
						recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					nonASCII++
					if nonASCII > 8 {
						goto callKeiserStrFast
					}
					if b >= 0xC2 && b <= 0xDF {
						if tz < 63 {
							if byteAt(base, pos+1)&0xC0 == 0x80 {
								bad &^= uint64(3) << uint(tz&63)
								continue
							}
							recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						if pos+1 < n && byteAt(base, pos+1)&0xC0 == 0x80 {
							blockStart += 65
							goto nextStrFastBlock
						}
						goto callKeiserStrFast
					}
					if b >= 0xE0 && b <= 0xEF && tz <= 60 {
						u := u32At(base, pos)
						if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
							bad &^= uint64(7) << uint(tz&63)
							continue
						}
						recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					if b >= 0xF0 && tz <= 59 {
						u := u32At(base, pos)
						hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
						if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
							bad &^= uint64(15) << uint(tz&63)
							continue
						}
						recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					if b < 0xC2 || b > 0xF4 {
						recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					goto callKeiserStrFast
				}
				blockStart += 64
			nextStrFastBlock:
			}
			break
		}

		//nolint:gosec // bounded by blockStart+64 <= n
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
		//nolint:gosec // bounded by blockStart+64 <= n
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))

		qMask := (uint64(v1.Equal(vQ).ToBits()) << 32) | uint64(v0.Equal(vQ).ToBits())
		bsMask := (uint64(v1.Equal(vB).ToBits()) << 32) | uint64(v0.Equal(vB).ToBits())
		ctrlOrNonASCII := (uint64(v20.Greater(v1).ToBits()) << 32) | uint64(v20.Greater(v0).ToBits())

		cls0 := vLutLow.PermuteOrZeroGrouped(v0).And(
			vLutHigh.PermuteOrZeroGrouped(v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		op0 := cls0.Greater(v02).ToBits()
		any0 := cls0.Greater(vZero).ToBits()
		dig0 := vNeg.Greater(v0.Add(v50)).ToBits()

		cls1 := vLutLow.PermuteOrZeroGrouped(v1).And(
			vLutHigh.PermuteOrZeroGrouped(v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		op1 := cls1.Greater(v02).ToBits()
		any1 := cls1.Greater(vZero).ToBits()
		dig1 := vNeg.Greater(v1.Add(v50)).ToBits()

		opMask := (uint64(op1) << 32) | uint64(op0)
		anyMask := (uint64(any1) << 32) | uint64(any0)
		wsMask := anyMask &^ opMask
		digitMask := (uint64(dig1) << 32) | uint64(dig0)

		var escaped, nextPrevEsc uint64
		if bsMask != 0 || prevEscaped != 0 {
			if prevEscaped == 0 && (bsMask&(bsMask<<1)) == 0 {
				escaped = bsMask << 1
				nextPrevEsc = bsMask >> 63
			} else {
				pe := bsMask &^ prevEscaped
				starts := pe &^ (pe << 1)
				evenSeries := pe + (starts & evenBits)
				oddRuns := evenSeries & pe
				escaped = ((evenSeries ^ pe) & oddBits) | ((oddRuns << 1) & evenBits) | prevEscaped
				nextPrevEsc = oddRuns >> 63
			}
		}

		unescapedQuotes := qMask &^ escaped
		var inString uint64
		if unescapedQuotes != 0 {
			x := unescapedQuotes
			x ^= x << 1
			x ^= x << 2
			x ^= x << 4
			x ^= x << 8
			x ^= x << 16
			x ^= x << 32
			inString = x
		}
		nextPrevInString := uint64(int64(inString) >> 63)

		stringBody := inString &^ unescapedQuotes
		outsideString := ^(inString | unescapedQuotes)

		if (bsMask&^stringBody)|((ctrlOrNonASCII&^wsMask)&outsideString) != 0 {
			return nil, "", fastFallback, true
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= n {
					truncStrEnd = pos
					continue
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 < n {
						if charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+5)]&flagHex == 0 {
							return nil, "", fastFallback, true
						}
						continue
					}
					for j := pos + 2; j < n; j++ {
						if charFlags[byteAt(base, j)]&flagHex == 0 {
							return nil, "", fastFallback, true
						}
					}
					truncStrEnd = pos
					continue
				}
				return nil, "", fastFallback, true
			}
		}

		badInside := ctrlOrNonASCII & stringBody
		var nextPrevHigh uint64
		if badInside != 0 {
			if utf8CheckedPos == blockStart {
				nextPrevHigh = (badInside >> 63) & nextPrevInString
			} else {
				remBad := badInside
				for k := 0; k < 8 && remBad != 0; k++ {
					tz := bits.TrailingZeros64(remBad)
					b := byteAt(base, blockStart+tz)
					if b >= 0xC2 && b <= 0xDF && tz <= 62 && (stringBody&(uint64(2)<<uint(tz&63))) != 0 && byteAt(base, blockStart+tz+1)&0xC0 == 0x80 {
						remBad &^= uint64(3) << uint(tz&63)
						continue
					}
					if b >= 0xE0 && b <= 0xEF && tz <= 60 && (stringBody&(uint64(6)<<uint(tz&63))) == (uint64(6)<<uint(tz&63)) {
						u := u32At(base, blockStart+tz)
						if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
							remBad &^= uint64(7) << uint(tz&63)
							continue
						}
					}
					if b >= 0xF0 && tz <= 59 && (stringBody&(uint64(14)<<uint(tz&63))) == (uint64(14)<<uint(tz&63)) {
						u := u32At(base, blockStart+tz)
						hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
						if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
							remBad &^= uint64(15) << uint(tz&63)
							continue
						}
					}
					break
				}
				if remBad != 0 {
					for m := badInside; m != 0; m &= m - 1 {
						if byteAt(base, blockStart+bits.TrailingZeros64(m)) < 0x20 {
							return nil, "", fastFallback, true
						}
					}
					goto callStage1UTF8Fast
				}
			}
		}

		prevEscaped = nextPrevEsc
		prevInString = nextPrevInString
		prevHigh = nextPrevHigh

		quoteOpen := inString & unescapedQuotes
		pseudo := outsideString &^ anyMask
		scalarStart := pseudo &^ ((pseudo << 1) | prevWasScalar)
		prevWasScalar = pseudo >> 63

		tokens := (opMask & outsideString) | quoteOpen | scalarStart
		for tokens != 0 {
			tz := bits.TrailingZeros64(tokens)
			tokens &= tokens - 1
			pos := blockStart + tz
			b := byteAt(base, pos)

			switch state {
			case stAfterArrVal:
				if b == ',' {
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValFast
				}
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stAfterObjVal:
				if b == ',' {
					if tokens == 0 {
						state = stObjKey
						continue
					}
					tz2 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz2) != '"' {
						recordSIMDHint(hint, blockStart+tz2, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					lastQuotePos = blockStart + tz2
					lastStrIsKey = true
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return nil, "", fastFallback, true
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValFast
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stObjKey:
				if b != '"' {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				lastQuotePos = pos
				lastStrIsKey = true
				if tokens == 0 {
					state = stObjColon
					continue
				}
				tz3 := bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				if byteAt(base, blockStart+tz3) != ':' {
					return nil, "", fastFallback, true
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValFast

			case stObjColon:
				if b != ':' {
					return nil, "", fastFallback, true
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValFast

			case stObjFirst:
				if b == '"' {
					lastQuotePos = pos
					lastStrIsKey = true
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return nil, "", fastFallback, true
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValFast
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stArrFirst:
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}

			case stVal:

			default: // stDone: check valid NDJSON handoff
				if maxObservedDepth < maxDepth {
					wsStart := pos
					hasNL := false
					for wsStart > 0 && charFlags[byteAt(base, wsStart-1)]&flagWhitespace != 0 {
						if byteAt(base, wsStart-1) == '\n' {
							hasNL = true
						}
						wsStart--
					}
					if hasNL {
						outB, outS, st := tryFastNDJSONAVX2(dst, src, wantStr, wsStart, pos, maxDepth-1)
						return outB, outS, st, true
					}
				}
				return nil, "", fastFallback, true
			}

		handleValFast:
			if b == '"' {
				lastQuotePos = pos
				lastStrIsKey = false
				state = curAfterState
				continue
			}
			if b-'0' <= 9 || b == '-' {
				r := tz
				nb := b
				if nb == '-' {
					r++
					if r >= 64 {
						p := blockStart + 64
						if p >= n {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						nb = byteAt(base, p)
						if nb != '0' && nb-'1' > 8 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						goto numAfterIntFast
					}
					nb = byteAt(base, blockStart+r)
				}
				if nb == '0' {
					r++
				} else if nb-'1' <= 8 {
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
				} else {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				if r >= 64 {
					goto numAfterIntFast
				}
				if byteAt(base, blockStart+r) == '.' {
					r++
					if r >= 64 {
						goto numAfterDotFast
					}
					if digitMask&(uint64(1)<<uint(r&63)) == 0 {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					if r >= 64 {
						goto numFracTailFast
					}
				}
				if (byteAt(base, blockStart+r) | 0x20) == 'e' {
					goto numExpFast
				}
				if pseudo&(uint64(1)<<uint(r&63)) != 0 {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				state = curAfterState
				continue

			numAfterIntFast:
				{
					p := blockStart + 64
					if b == '-' && tz == 63 {
						if byteAt(base, p) == '0' {
							p++
						} else {
							p++
							for p < n && byteAt(base, p)-'0' <= 9 {
								p++
							}
						}
					} else if nb != '0' {
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && byteAt(base, p) == '.' {
						p++
						if p >= n {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if byteAt(base, p)-'0' > 9 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						p++
						for p+8 <= n {
							w := u64At(base, p)
							d := w ^ 0x3030303030303030
							bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
							if bad != 0 {
								p += bits.TrailingZeros64(bad) >> 3
								goto numAfterFrac1Fast
							}
							p += 8
						}
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					numAfterFrac1Fast:
					}
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if byteAt(base, p)-'0' > 9 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
					continue
				}

			numAfterDotFast:
				{
					p := blockStart + 64
					if p >= n {
						outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
						return outB, outS, st, true
					}
					if byteAt(base, p)-'0' > 9 {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					p++
					for p+8 <= n {
						w := u64At(base, p)
						d := w ^ 0x3030303030303030
						bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
						if bad != 0 {
							p += bits.TrailingZeros64(bad) >> 3
							goto numAfterFrac2Fast
						}
						p += 8
					}
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
				numAfterFrac2Fast:
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if byteAt(base, p)-'0' > 9 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
					continue
				}

			numFracTailFast:
				{
					p := blockStart + 64
					for p+8 <= n {
						w := u64At(base, p)
						d := w ^ 0x3030303030303030
						bad := (d | (d + 0x0606060606060606)) & 0xF0F0F0F0F0F0F0F0
						if bad != 0 {
							p += bits.TrailingZeros64(bad) >> 3
							goto numAfterFrac3Fast
						}
						p += 8
					}
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
				numAfterFrac3Fast:
					if p < n && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= n {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if byteAt(base, p)-'0' > 9 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						p++
						for p < n && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
					continue
				}

			numExpFast:
				{
					p := blockStart + r + 1
					if p < n && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
						p++
					}
					if p >= n {
						outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
						return outB, outS, st, true
					}
					if byteAt(base, p)-'0' > 9 {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					p++
					for p < n && byteAt(base, p)-'0' <= 9 {
						p++
					}
					if p < n && !scalarTerm[byteAt(base, p)] {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
					continue
				}
			}

			switch b {
			case '{':
				if depth >= maxDepth {
					return nil, "", fastFallback, true
				}
				if depth >= 128 {
					return nil, "", fastFallback, false
				}
				if depth < 64 {
					stack0 |= uint64(1) << uint(depth&63)
				} else {
					stack1 |= uint64(1) << uint((depth-64)&63)
				}
				depth++
				if depth > maxObservedDepth {
					maxObservedDepth = depth
				}
				curAfterState = stAfterObjVal
				state = stObjFirst
			case '[':
				if depth >= maxDepth {
					return nil, "", fastFallback, true
				}
				if depth >= 128 {
					return nil, "", fastFallback, false
				}
				if depth < 64 {
					stack0 &^= uint64(1) << uint(depth&63)
				} else {
					stack1 &^= uint64(1) << uint((depth-64)&63)
				}
				depth++
				if depth > maxObservedDepth {
					maxObservedDepth = depth
				}
				curAfterState = stAfterArrVal
				state = stArrFirst
				if pos+65 <= n {
					nb := byteAt(base, pos+1)
					if nb == '-' || nb-'0' <= 9 {
						numArrPos = pos + 1
						goto callNumArrFast
					}
					if nb == '[' || nb <= ' ' {
						p2 := pos + 1
						for p2 < pos+8 && (byteAt(base, p2) == '[' || byteAt(base, p2) <= ' ') {
							p2++
						}
						if b2 := byteAt(base, p2); b2 == '-' || b2-'0' <= 9 || b2 == '[' {
							numArrPos = pos + 1
							goto callNumArrFast
						}
					}
				}
			case 't':
				if pos+4 > n || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				state = curAfterState
			case 'f':
				if pos+5 > n || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < n && !scalarTerm[byteAt(base, pos+5)]) {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				state = curAfterState
			case 'n':
				if pos+4 > n || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				state = curAfterState
			default:
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true
			}
		}

		blockStart += 64
	}

	// Inlined <64B tail reuses YMM constants already pinned in registers.
	if blockStart < n {
		rem := n - blockStart
		shift := uint((64 - rem) & 63)
		validMask := (uint64(1) << uint(rem&63)) - 1

		//nolint:gosec // overlapping read from [n-64, n) strictly in-bounds since n >= 64
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, n-64)))
		//nolint:gosec // overlapping read from [n-32, n) strictly in-bounds since n >= 64
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, n-32)))

		qMask := ((uint64(v1.Equal(vQ).ToBits()) << 32) | uint64(v0.Equal(vQ).ToBits())) >> shift
		bsMask := ((uint64(v1.Equal(vB).ToBits()) << 32) | uint64(v0.Equal(vB).ToBits())) >> shift
		ctrlOrNonASCII := ((uint64(v20.Greater(v1).ToBits()) << 32) | uint64(v20.Greater(v0).ToBits())) >> shift

		cls0 := vLutLow.PermuteOrZeroGrouped(v0).And(
			vLutHigh.PermuteOrZeroGrouped(v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))
		cls1 := vLutLow.PermuteOrZeroGrouped(v1).And(
			vLutHigh.PermuteOrZeroGrouped(v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)))

		opMask := ((uint64(cls1.Greater(v02).ToBits()) << 32) | uint64(cls0.Greater(v02).ToBits())) >> shift
		anyMask := ((uint64(cls1.Greater(vZero).ToBits()) << 32) | uint64(cls0.Greater(vZero).ToBits())) >> shift
		wsMask := anyMask &^ opMask
		digitMask := ((uint64(vNeg.Greater(v1.Add(v50)).ToBits()) << 32) | uint64(vNeg.Greater(v0.Add(v50)).ToBits())) >> shift

		var escaped uint64
		if bsMask != 0 || prevEscaped != 0 {
			pe := bsMask &^ prevEscaped
			starts := pe &^ (pe << 1)
			evenSeries := pe + (starts & evenBits)
			oddRuns := evenSeries & pe
			escaped = (((evenSeries ^ pe) & oddBits) | ((oddRuns << 1) & evenBits) | prevEscaped) & validMask
		}

		unescapedQuotes := qMask &^ escaped
		rawInString := prevInString
		if unescapedQuotes != 0 {
			x := unescapedQuotes
			x ^= x << 1
			x ^= x << 2
			x ^= x << 4
			x ^= x << 8
			x ^= x << 16
			x ^= x << 32
			rawInString = x ^ prevInString
		}
		prevInString = (rawInString >> uint((rem-1)&63)) & 1

		inString := rawInString & validMask
		stringBody := inString &^ unescapedQuotes
		outsideString := validMask &^ (inString | unescapedQuotes)

		if (bsMask&^stringBody)|((ctrlOrNonASCII&^wsMask)&outsideString) != 0 {
			return nil, "", fastFallback, true
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= n {
					truncStrEnd = pos
					continue
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 < n {
						if charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
							charFlags[byteAt(base, pos+5)]&flagHex == 0 {
							return nil, "", fastFallback, true
						}
						continue
					}
					for j := pos + 2; j < n; j++ {
						if charFlags[byteAt(base, j)]&flagHex == 0 {
							return nil, "", fastFallback, true
						}
					}
					truncStrEnd = pos
					continue
				}
				return nil, "", fastFallback, true
			}
		}

		badInside := ctrlOrNonASCII & stringBody
		if prevHigh != 0 {
			p := blockStart - 1
			for k := 0; k < 3 && p > 0 && byteAt(base, p)&0xC0 == 0x80; k++ {
				p--
			}
			if p > 0 && byteAt(base, p-1) >= 0x80 && byteAt(base, p)&0xC0 == 0x80 {
				p--
			}
			endP := validateOneUTF8Rune(src, p, n)
			if endP < blockStart {
				return nil, "", fastFallback, true
			}
			if endP > blockStart {
				if (stringBody & ((uint64(1) << uint((endP-blockStart)&63)) - 1)) != ((uint64(1) << uint((endP-blockStart)&63)) - 1) {
					return nil, "", fastFallback, true
				}
				badInside &^= (uint64(1) << uint((endP-blockStart)&63)) - 1
			}
		}
		if badInside != 0 {
			for badInside != 0 {
				tz := bits.TrailingZeros64(badInside)
				pos := blockStart + tz
				b := byteAt(base, pos)
				if b < 0x80 {
					return nil, "", fastFallback, true
				}
				for {
					next := validateOneUTF8Rune(src, pos, n)
					if next < 0 {
						return nil, "", fastFallback, true
					}
					for cPos := pos + 1; cPos < next; cPos++ {
						if byteAt(base, cPos) == '"' {
							return nil, "", fastFallback, true
						}
					}
					pos = next
					if pos >= n {
						goto afterUTF8TailFast
					}
					b = byteAt(base, pos)
					if b < 0x80 {
						break
					}
				}
				badInside &= ^uint64(0) << uint((pos-blockStart)&63)
			}
		afterUTF8TailFast:
		}

		quoteOpen := inString & unescapedQuotes
		pseudo := outsideString &^ anyMask
		scalarStart := pseudo &^ ((pseudo << 1) | prevWasScalar)

		tokens := (opMask & outsideString) | quoteOpen | scalarStart
		for tokens != 0 {
			tz := bits.TrailingZeros64(tokens)
			tokens &= tokens - 1
			pos := blockStart + tz
			b := byteAt(base, pos)

			switch state {
			case stAfterArrVal:
				if b == ',' {
					state = stVal
					continue
				}
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stAfterObjVal:
				if b == ',' {
					state = stObjKey
					continue
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stObjKey:
				if b != '"' {
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}
				lastQuotePos = pos
				lastStrIsKey = true
				state = stObjColon
				continue

			case stObjColon:
				if b != ':' {
					return nil, "", fastFallback, true
				}
				state = stVal
				continue

			case stObjFirst:
				if b == '"' {
					lastQuotePos = pos
					lastStrIsKey = true
					state = stObjColon
					continue
				}
				if b == '}' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				recordSIMDHint(hint, pos, stack0, stack1, depth)
				return nil, "", fastFallback, true

			case stArrFirst:
				if b == ']' {
					depth--
					if depth == 0 {
						curAfterState = stDone
						state = stDone
					} else if d := depth - 1; d < 64 {
						curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
						state = curAfterState
					} else {
						curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
						state = curAfterState
					}
					continue
				}
				fallthrough

			case stVal:
				if b == '"' {
					lastQuotePos = pos
					lastStrIsKey = false
					state = curAfterState
					continue
				}
				if b-'0' <= 9 || b == '-' {
					r := tz
					nb := b
					if nb == '-' {
						r++
						if r >= rem {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						nb = byteAt(base, blockStart+r)
					}
					if nb == '0' {
						r++
					} else if nb-'1' <= 8 {
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					} else {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					if r < rem && byteAt(base, blockStart+r) == '.' {
						r++
						if r >= rem {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if digitMask&(uint64(1)<<uint(r&63)) == 0 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && (byteAt(base, blockStart+r)|0x20) == 'e' {
						r++
						if r < rem && (byteAt(base, blockStart+r) == '+' || byteAt(base, blockStart+r) == '-') {
							r++
						}
						if r >= rem {
							outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, nil, depth)
							return outB, outS, st, true
						}
						if digitMask&(uint64(1)<<uint(r&63)) == 0 {
							recordSIMDHint(hint, pos, stack0, stack1, depth)
							return nil, "", fastFallback, true
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && pseudo&(uint64(1)<<uint(r&63)) != 0 {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
					continue
				}
				switch b {
				case '{':
					if depth >= maxDepth {
						return nil, "", fastFallback, true
					}
					if depth >= 128 {
						return nil, "", fastFallback, false
					}
					if depth < 64 {
						stack0 |= uint64(1) << uint(depth&63)
					} else {
						stack1 |= uint64(1) << uint((depth-64)&63)
					}
					depth++
					if depth > maxObservedDepth {
						maxObservedDepth = depth
					}
					curAfterState = stAfterObjVal
					state = stObjFirst
				case '[':
					if depth >= maxDepth {
						return nil, "", fastFallback, true
					}
					if depth >= 128 {
						return nil, "", fastFallback, false
					}
					if depth < 64 {
						stack0 &^= uint64(1) << uint(depth&63)
					} else {
						stack1 &^= uint64(1) << uint((depth-64)&63)
					}
					depth++
					if depth > maxObservedDepth {
						maxObservedDepth = depth
					}
					curAfterState = stAfterArrVal
					state = stArrFirst
				case 't':
					if pos+4 > n || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
				case 'f':
					if pos+5 > n || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < n && !scalarTerm[byteAt(base, pos+5)]) {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
				case 'n':
					if pos+4 > n || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < n && !scalarTerm[byteAt(base, pos+4)]) {
						recordSIMDHint(hint, pos, stack0, stack1, depth)
						return nil, "", fastFallback, true
					}
					state = curAfterState
				default:
					recordSIMDHint(hint, pos, stack0, stack1, depth)
					return nil, "", fastFallback, true
				}

			default: // stDone
				if maxObservedDepth < maxDepth {
					wsStart := pos
					hasNL := false
					for wsStart > 0 && charFlags[byteAt(base, wsStart-1)]&flagWhitespace != 0 {
						if byteAt(base, wsStart-1) == '\n' {
							hasNL = true
						}
						wsStart--
					}
					if hasNL {
						outB, outS, st := tryFastNDJSONAVX2(dst, src, wantStr, wsStart, pos, maxDepth-1)
						return outB, outS, st, true
					}
				}
				return nil, "", fastFallback, true
			}
		}
	}

finishFastEOF:
	archsimd.ClearAVXUpperBits()
	return finishFastAVX2EOF(dst, src, srcStr, wantStr, state, depth, stack0, stack1, prevInString != 0, lastQuotePos, truncStrEnd, lastStrIsKey)

callKeiserStrFast:
	{
		endPos, kind := scanStringBodyKeiserAVX2(src, lastQuotePos+1, blockStart, prevEscaped, prevHigh)
		switch kind {
		case strClosed:
			prevInString = 0
			prevEscaped = 0
			prevHigh = 0
			prevWasScalar = 0
			truncStrEnd = n
			blockStart = endPos
			goto loadConsts
		case strTruncated:
			if lastStrIsKey {
				outB, outS, st := emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, lastQuotePos, endPos, stack0, stack1, nil, depth)
				return outB, outS, st, true
			}
			outB, outS, st := emitTruncatedValueStringAny(dst, src, srcStr, wantStr, lastQuotePos, endPos, stack0, stack1, nil, depth)
			return outB, outS, st, true
		default:
			recordSIMDHint(hint, lastQuotePos, stack0, stack1, depth)
			return nil, "", fastFallback, true
		}
	}

callStage1UTF8Fast:
	{
		if !validateUTF8Keiser64(base, blockStart, 0) {
			return nil, "", fastFallback, true
		}
		utf8CheckedPos = blockStart
		goto loadConsts
	}

callNumArrFast:
	{
		endPos, endDepth, maxArrD, st := scanNumberArrayFast(src, numArrPos, depth, maxDepth, true)
		if maxArrD > maxObservedDepth {
			maxObservedDepth = maxArrD
		}
		switch st {
		case numArrClosed:
			depth = endDepth
			if depth == 0 {
				curAfterState = stDone
				state = stDone
			} else if d := depth - 1; d < 64 {
				curAfterState = stAfterArrVal + uint8((stack0>>uint(d&63))&1)
				state = curAfterState
			} else {
				curAfterState = stAfterArrVal + uint8((stack1>>uint((d-64)&63))&1)
				state = curAfterState
			}
			prevInString = 0
			prevEscaped = 0
			prevHigh = 0
			prevWasScalar = 0
			blockStart = endPos
			goto loadConsts
		case numArrNeedValue:
			if endDepth > 128 {
				return nil, "", fastFallback, false
			}
			clearArrayRangeBits(&stack0, &stack1, depth, endDepth)
			depth = endDepth
			curAfterState = stAfterArrVal
			state = stVal
			prevInString = 0
			prevEscaped = 0
			prevHigh = 0
			prevWasScalar = 0
			blockStart = endPos
			goto loadConsts
		case numArrTruncatedZero, numArrTruncatedWS, numArrTruncatedComma:
			clearArrayRangeBits(&stack0, &stack1, depth, min(endDepth, 128))
			var ov []byte
			if endDepth > 128 {
				ov = make([]byte, endDepth-128)
				for k := range ov {
					ov[k] = kindArray
				}
			}
			switch st {
			case numArrTruncatedZero:
				outB, outS, fst := emitTruncatedAny(dst, src, srcStr, wantStr, n, "0", n, n, stack0, stack1, ov, endDepth)
				return outB, outS, fst, true
			case numArrTruncatedWS:
				outB, outS, fst := emitTruncatedAny(dst, src, srcStr, wantStr, endPos, "", endPos, n, stack0, stack1, ov, endDepth)
				return outB, outS, fst, true
			default: // numArrTruncatedComma
				outB, outS, fst := emitTruncatedAny(dst, src, srcStr, wantStr, endPos, "", endPos+1, n, stack0, stack1, ov, endDepth)
				return outB, outS, fst, true
			}
		default: // numArrInvalid
			if endDepth <= 128 {
				clearArrayRangeBits(&stack0, &stack1, depth, endDepth)
				recordSIMDHint(hint, endPos, stack0, stack1, endDepth)
			}
			return nil, "", fastFallback, true
		}
	}
}

//go:noinline
func finishFastAVX2EOF(
	dst, src []byte,
	srcStr string,
	wantStr bool,
	state uint8,
	depth int,
	stack0, stack1 uint64,
	endInString bool,
	lastQuotePos, truncStrEnd int,
	lastStrIsKey bool,
) ([]byte, string, fastScanStatus, bool) {
	if endInString {
		if !utf8ValidTail4(src, lastQuotePos+1, truncStrEnd) {
			return nil, "", fastFallback, true
		}
		if lastStrIsKey {
			outB, outS, st := emitTruncatedKeyStringAny(dst, src, srcStr, wantStr, lastQuotePos, truncStrEnd, stack0, stack1, nil, depth)
			return outB, outS, st, true
		}
		outB, outS, st := emitTruncatedValueStringAny(dst, src, srcStr, wantStr, lastQuotePos, truncStrEnd, stack0, stack1, nil, depth)
		return outB, outS, st, true
	}
	if state == stDone {
		return nil, "", fastValid, true
	}
	if depth == 0 {
		return nil, "", fastFallback, true
	}

	n := len(src)
	end := n
	for end > 0 && charFlags[src[end-1]]&flagWhitespace != 0 {
		end--
	}
	switch state {
	case stObjFirst, stArrFirst, stAfterObjVal, stAfterArrVal:
		outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, end, "", end, n, stack0, stack1, nil, depth)
		return outB, outS, st, true
	case stObjColon:
		outB, outS, st := emitTruncatedKeyAny(dst, src, srcStr, wantStr, end, ":", end, n, stack0, stack1, nil, depth)
		return outB, outS, st, true
	case stObjKey:
		commaPos := end - 1
		if commaPos > 0 && charFlags[src[commaPos-1]]&flagWhitespace != 0 {
			return nil, "", fastFallback, true
		}
		outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, stack0, stack1, nil, depth)
		return outB, outS, st, true
	case stVal:
		if end > 0 && src[end-1] == ':' {
			outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, n, "null", n, n, stack0, stack1, nil, depth)
			return outB, outS, st, true
		}
		commaPos := end - 1
		if commaPos > 0 && charFlags[src[commaPos-1]]&flagWhitespace != 0 {
			return nil, "", fastFallback, true
		}
		outB, outS, st := emitTruncatedAny(dst, src, srcStr, wantStr, commaPos, "", commaPos+1, n, stack0, stack1, nil, depth)
		return outB, outS, st, true
	default:
		return nil, "", fastFallback, true
	}
}
