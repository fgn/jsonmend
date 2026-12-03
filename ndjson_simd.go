//go:build amd64 && goexperiment.simd

package jsonmend

import (
	"math/bits"
	"simd/archsimd"
	"slices"
	"unsafe"
)

// tryFastNDJSONAVX2 validates lines 2..m of a strict valid NDJSON document in a single
// zero-spill 64B AVX2 pass (with zero-VPSHUFB long-string jumps + Keiser-Lemire UTF-8)
// and emits the wrapped JSON array with one ClearAVXUpperBits before bulk memmove.
//
//go:noinline
func tryFastNDJSONAVX2(dst, src []byte, wantStr bool, firstValEnd, nextStart, lineMaxDepth int) ([]byte, string, fastScanStatus) {
	if lineMaxDepth <= 0 {
		return nil, "", fastFallback
	}
	sub := src[nextStart:]
	subN := len(sub)
	if subN < simdMinLen {
		return tryFastNDJSONSWAR(dst, src, wantStr, firstValEnd, nextStart, lineMaxDepth+1)
	}

	var ends [1024]int
	ends[0] = firstValEnd
	count := 1
	tailStart := nextStart

	//nolint:gosec // bounded by subN >= 64 and blockStart+64 <= subN
	base := unsafe.Pointer(unsafe.SliceData(sub))

	var (
		prevEscaped   uint64
		prevInString  uint64
		prevHigh      uint64
		prevWasScalar uint64
		stack0        uint64
		stack1        uint64
		depth         int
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

	for blockStart+64 <= subN {
		//nolint:gosec // bounded by blockStart+64 <= subN
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
		//nolint:gosec // bounded by blockStart+64 <= subN
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))

		qMask := (uint64(v1.Equal(vQ).ToBits()) << 32) | uint64(v0.Equal(vQ).ToBits())
		bsMask := (uint64(v1.Equal(vB).ToBits()) << 32) | uint64(v0.Equal(vB).ToBits())
		ctrlOrNonASCII := (uint64(v20.Greater(v1).ToBits()) << 32) | uint64(v20.Greater(v0).ToBits())

		if prevInString != 0 {
			if (qMask | bsMask | ctrlOrNonASCII | prevEscaped | prevHigh) == 0 {
				blockStart += 64
				continue
			}
			if prevHigh != 0 {
				goto callKeiserStrND
			}

			var escaped, nextPrevEsc uint64
			if (bsMask | prevEscaped) != 0 {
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

			if unescQ := qMask &^ escaped; unescQ != 0 {
				tzQ := bits.TrailingZeros64(unescQ)
				beforeMask := (uint64(1) << uint(tzQ&63)) - 1
				bad := ctrlOrNonASCII & beforeMask
				for k := 0; k < 8 && bad != 0; k++ {
					tz := bits.TrailingZeros64(bad)
					b := byteAt(base, blockStart+tz)
					if b >= 0xC2 && b <= 0xDF && tz+1 < tzQ && byteAt(base, blockStart+tz+1)&0xC0 == 0x80 {
						bad &^= uint64(3) << uint(tz&63)
						continue
					}
					if b >= 0xE0 && b <= 0xEF && tz+2 < tzQ {
						u := u32At(base, blockStart+tz)
						if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
							bad &^= uint64(7) << uint(tz&63)
							continue
						}
					}
					if b >= 0xF0 && tz+3 < tzQ {
						u := u32At(base, blockStart+tz)
						hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
						if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
							bad &^= uint64(15) << uint(tz&63)
							continue
						}
					}
					goto callKeiserStrND
				}
				if bad != 0 {
					goto callKeiserStrND
				}
				for escStarts := (bsMask &^ escaped) & beforeMask; escStarts != 0; {
					tz := bits.TrailingZeros64(escStarts)
					escStarts &= escStarts - 1
					pos := blockStart + tz
					esc := byteAt(base, pos+1)
					if extraFlags[esc]&flagValidEscape != 0 {
						continue
					}
					if esc == 'u' && pos+5 < subN &&
						charFlags[byteAt(base, pos+2)]&flagHex != 0 &&
						charFlags[byteAt(base, pos+3)]&flagHex != 0 &&
						charFlags[byteAt(base, pos+4)]&flagHex != 0 &&
						charFlags[byteAt(base, pos+5)]&flagHex != 0 {
						continue
					}
					return nil, "", fastFallback
				}
				prevInString = 0
				prevEscaped = 0
				prevHigh = 0
				prevWasScalar = 0
				blockStart += tzQ + 1
				continue
			}

			bad := ctrlOrNonASCII
			for k := 0; k < 8 && bad != 0; k++ {
				tz := bits.TrailingZeros64(bad)
				b := byteAt(base, blockStart+tz)
				if b >= 0xC2 && b <= 0xDF && tz <= 62 && byteAt(base, blockStart+tz+1)&0xC0 == 0x80 {
					bad &^= uint64(3) << uint(tz&63)
					continue
				}
				if b >= 0xE0 && b <= 0xEF && tz <= 60 {
					u := u32At(base, blockStart+tz)
					if (u&0x00C0C000) == 0x00808000 && (u&0x20FF) != 0x00E0 && (u&0x20FF) != 0x20ED {
						bad &^= uint64(7) << uint(tz&63)
						continue
					}
				}
				if b >= 0xF0 && tz <= 59 {
					u := u32At(base, blockStart+tz)
					hi16 := (uint32(b) << 8) | uint32(byte(u>>8))
					if (u&0xC0C0C000) == 0x80808000 && hi16 >= 0xF090 && hi16 <= 0xF48F {
						bad &^= uint64(15) << uint(tz&63)
						continue
					}
				}
				goto callKeiserStrND
			}
			if bad != 0 {
				goto callKeiserStrND
			}
			for escStarts := bsMask &^ escaped; escStarts != 0; {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= subN {
					return nil, "", fastFallback
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' && pos+5 < subN &&
					charFlags[byteAt(base, pos+2)]&flagHex != 0 &&
					charFlags[byteAt(base, pos+3)]&flagHex != 0 &&
					charFlags[byteAt(base, pos+4)]&flagHex != 0 &&
					charFlags[byteAt(base, pos+5)]&flagHex != 0 {
					continue
				}
				return nil, "", fastFallback
			}
			prevEscaped = nextPrevEsc
			blockStart += 64
			continue
		}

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
			return nil, "", fastFallback
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= subN {
					return nil, "", fastFallback
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 >= subN ||
						charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+5)]&flagHex == 0 {
						return nil, "", fastFallback
					}
					continue
				}
				return nil, "", fastFallback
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
							return nil, "", fastFallback
						}
					}
					goto callStage1UTF8ND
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

		redispatch:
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
					goto handleValND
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
				return nil, "", fastFallback

			case stAfterObjVal:
				if b == ',' {
					if tokens == 0 {
						state = stObjKey
						continue
					}
					tz2 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz2) != '"' {
						return nil, "", fastFallback
					}
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return nil, "", fastFallback
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValND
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
				return nil, "", fastFallback

			case stObjKey:
				if b != '"' {
					return nil, "", fastFallback
				}
				if tokens == 0 {
					state = stObjColon
					continue
				}
				tz3 := bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				if byteAt(base, blockStart+tz3) != ':' {
					return nil, "", fastFallback
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValND

			case stObjColon:
				if b != ':' {
					return nil, "", fastFallback
				}
				if tokens == 0 {
					state = stVal
					continue
				}
				tz = bits.TrailingZeros64(tokens)
				tokens &= tokens - 1
				pos = blockStart + tz
				b = byteAt(base, pos)
				goto handleValND

			case stObjFirst:
				if b == '"' {
					if tokens == 0 {
						state = stObjColon
						continue
					}
					tz3 := bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					if byteAt(base, blockStart+tz3) != ':' {
						return nil, "", fastFallback
					}
					if tokens == 0 {
						state = stVal
						continue
					}
					tz = bits.TrailingZeros64(tokens)
					tokens &= tokens - 1
					pos = blockStart + tz
					b = byteAt(base, pos)
					goto handleValND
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
				return nil, "", fastFallback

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

			default: // stDone: next NDJSON value boundary
				wsStart := pos
				for wsStart > 0 && charFlags[byteAt(base, wsStart-1)]&flagWhitespace != 0 {
					wsStart--
				}
				if wsStart == pos {
					return nil, "", fastFallback
				}
				if count < len(ends) {
					ends[count] = nextStart + wsStart
					tailStart = nextStart + pos
				}
				count++
				state = stVal
				goto redispatch
			}

		handleValND:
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
						if p >= subN {
							return nil, "", fastFallback
						}
						nb = byteAt(base, p)
						if nb != '0' && nb-'1' > 8 {
							return nil, "", fastFallback
						}
						goto numAfterIntND
					}
					nb = byteAt(base, blockStart+r)
				}
				if nb == '0' {
					r++
				} else if nb-'1' <= 8 {
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
				} else {
					return nil, "", fastFallback
				}
				if r >= 64 {
					goto numAfterIntND
				}
				if byteAt(base, blockStart+r) == '.' {
					r++
					if r >= 64 {
						goto numAfterDotND
					}
					if digitMask&(uint64(1)<<uint(r&63)) == 0 {
						return nil, "", fastFallback
					}
					r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					if r >= 64 {
						goto numFracTailND
					}
				}
				if (byteAt(base, blockStart+r) | 0x20) == 'e' {
					goto numExpND
				}
				if pseudo&(uint64(1)<<uint(r&63)) != 0 {
					return nil, "", fastFallback
				}
				state = curAfterState
				continue

			numAfterIntND:
				{
					p := blockStart + 64
					if b == '-' && tz == 63 {
						if byteAt(base, p) == '0' {
							p++
						} else {
							p++
							for p < subN && byteAt(base, p)-'0' <= 9 {
								p++
							}
						}
					} else if nb != '0' {
						for p < subN && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < subN && byteAt(base, p) == '.' {
						p++
						if p >= subN || byteAt(base, p)-'0' > 9 {
							return nil, "", fastFallback
						}
						p++
						for p < subN && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < subN && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < subN && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= subN || byteAt(base, p)-'0' > 9 {
							return nil, "", fastFallback
						}
						p++
						for p < subN && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < subN && !scalarTerm[byteAt(base, p)] {
						return nil, "", fastFallback
					}
					state = curAfterState
					continue
				}

			numAfterDotND:
				{
					p := blockStart + 64
					if p >= subN || byteAt(base, p)-'0' > 9 {
						return nil, "", fastFallback
					}
					p++
					for p < subN && byteAt(base, p)-'0' <= 9 {
						p++
					}
					if p < subN && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < subN && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= subN || byteAt(base, p)-'0' > 9 {
							return nil, "", fastFallback
						}
						p++
						for p < subN && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < subN && !scalarTerm[byteAt(base, p)] {
						return nil, "", fastFallback
					}
					state = curAfterState
					continue
				}

			numFracTailND:
				{
					p := blockStart + 64
					for p < subN && byteAt(base, p)-'0' <= 9 {
						p++
					}
					if p < subN && (byteAt(base, p)|0x20) == 'e' {
						p++
						if p < subN && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
							p++
						}
						if p >= subN || byteAt(base, p)-'0' > 9 {
							return nil, "", fastFallback
						}
						p++
						for p < subN && byteAt(base, p)-'0' <= 9 {
							p++
						}
					}
					if p < subN && !scalarTerm[byteAt(base, p)] {
						return nil, "", fastFallback
					}
					state = curAfterState
					continue
				}

			numExpND:
				{
					p := blockStart + r + 1
					if p < subN && (byteAt(base, p) == '+' || byteAt(base, p) == '-') {
						p++
					}
					if p >= subN || byteAt(base, p)-'0' > 9 {
						return nil, "", fastFallback
					}
					p++
					for p < subN && byteAt(base, p)-'0' <= 9 {
						p++
					}
					if p < subN && !scalarTerm[byteAt(base, p)] {
						return nil, "", fastFallback
					}
					state = curAfterState
					continue
				}
			}

			switch b {
			case '{':
				if depth >= lineMaxDepth || depth >= 128 {
					return nil, "", fastFallback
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
				if depth >= lineMaxDepth || depth >= 128 {
					return nil, "", fastFallback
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
				if pos+4 > subN || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < subN && !scalarTerm[byteAt(base, pos+4)]) {
					return nil, "", fastFallback
				}
				state = curAfterState
			case 'f':
				if pos+5 > subN || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < subN && !scalarTerm[byteAt(base, pos+5)]) {
					return nil, "", fastFallback
				}
				state = curAfterState
			case 'n':
				if pos+4 > subN || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < subN && !scalarTerm[byteAt(base, pos+4)]) {
					return nil, "", fastFallback
				}
				state = curAfterState
			default:
				return nil, "", fastFallback
			}
		}

		blockStart += 64
	}

	if blockStart < subN {
		rem := subN - blockStart
		shift := uint((64 - rem) & 63)
		validMask := (uint64(1) << uint(rem&63)) - 1

		//nolint:gosec // overlapping read from [subN-64, subN) strictly in-bounds
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, subN-64)))
		//nolint:gosec // overlapping read from [subN-32, subN) strictly in-bounds
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, subN-32)))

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
			return nil, "", fastFallback
		}

		if escStarts := bsMask &^ escaped; escStarts != 0 {
			for escStarts != 0 {
				tz := bits.TrailingZeros64(escStarts)
				escStarts &= escStarts - 1
				pos := blockStart + tz
				if pos+1 >= subN {
					return nil, "", fastFallback
				}
				esc := byteAt(base, pos+1)
				if extraFlags[esc]&flagValidEscape != 0 {
					continue
				}
				if esc == 'u' {
					if pos+5 >= subN ||
						charFlags[byteAt(base, pos+2)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+3)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+4)]&flagHex == 0 ||
						charFlags[byteAt(base, pos+5)]&flagHex == 0 {
						return nil, "", fastFallback
					}
					continue
				}
				return nil, "", fastFallback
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
			endP := validateOneUTF8Rune(sub, p, subN)
			if endP < blockStart {
				return nil, "", fastFallback
			}
			if endP > blockStart {
				if (stringBody & ((uint64(1) << uint((endP-blockStart)&63)) - 1)) != ((uint64(1) << uint((endP-blockStart)&63)) - 1) {
					return nil, "", fastFallback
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
					return nil, "", fastFallback
				}
				for {
					next := validateOneUTF8Rune(sub, pos, subN)
					if next < 0 {
						return nil, "", fastFallback
					}
					for cPos := pos + 1; cPos < next; cPos++ {
						if byteAt(base, cPos) == '"' {
							return nil, "", fastFallback
						}
					}
					pos = next
					if pos >= subN {
						goto afterUTF8TailND
					}
					b = byteAt(base, pos)
					if b < 0x80 {
						break
					}
				}
				badInside &= ^uint64(0) << uint((pos-blockStart)&63)
			}
		afterUTF8TailND:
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

		redispatchTail:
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
				return nil, "", fastFallback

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
				return nil, "", fastFallback

			case stObjKey:
				if b != '"' {
					return nil, "", fastFallback
				}
				state = stObjColon
				continue

			case stObjColon:
				if b != ':' {
					return nil, "", fastFallback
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
				return nil, "", fastFallback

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
							return nil, "", fastFallback
						}
						nb = byteAt(base, blockStart+r)
					}
					if nb == '0' {
						r++
					} else if nb-'1' <= 8 {
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					} else {
						return nil, "", fastFallback
					}
					if r < rem && byteAt(base, blockStart+r) == '.' {
						r++
						if r >= rem || digitMask&(uint64(1)<<uint(r&63)) == 0 {
							return nil, "", fastFallback
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && (byteAt(base, blockStart+r)|0x20) == 'e' {
						r++
						if r < rem && (byteAt(base, blockStart+r) == '+' || byteAt(base, blockStart+r) == '-') {
							r++
						}
						if r >= rem || digitMask&(uint64(1)<<uint(r&63)) == 0 {
							return nil, "", fastFallback
						}
						r = bits.TrailingZeros64((^digitMask) & (^uint64(0) << uint(r&63)))
					}
					if r < rem && pseudo&(uint64(1)<<uint(r&63)) != 0 {
						return nil, "", fastFallback
					}
					state = curAfterState
					continue
				}
				switch b {
				case '{':
					if depth >= lineMaxDepth || depth >= 128 {
						return nil, "", fastFallback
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
					if depth >= lineMaxDepth || depth >= 128 {
						return nil, "", fastFallback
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
					if pos+4 > subN || byteAt(base, pos+1) != 'r' || byteAt(base, pos+2) != 'u' || byteAt(base, pos+3) != 'e' || (pos+4 < subN && !scalarTerm[byteAt(base, pos+4)]) {
						return nil, "", fastFallback
					}
					state = curAfterState
				case 'f':
					if pos+5 > subN || byteAt(base, pos+1) != 'a' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 's' || byteAt(base, pos+4) != 'e' || (pos+5 < subN && !scalarTerm[byteAt(base, pos+5)]) {
						return nil, "", fastFallback
					}
					state = curAfterState
				case 'n':
					if pos+4 > subN || byteAt(base, pos+1) != 'u' || byteAt(base, pos+2) != 'l' || byteAt(base, pos+3) != 'l' || (pos+4 < subN && !scalarTerm[byteAt(base, pos+4)]) {
						return nil, "", fastFallback
					}
					state = curAfterState
				default:
					return nil, "", fastFallback
				}

			default: // stDone
				wsStart := pos
				for wsStart > 0 && charFlags[byteAt(base, wsStart-1)]&flagWhitespace != 0 {
					wsStart--
				}
				if wsStart == pos {
					return nil, "", fastFallback
				}
				if count < len(ends) {
					ends[count] = nextStart + wsStart
					tailStart = nextStart + pos
				}
				count++
				state = stVal
				goto redispatchTail
			}
		}
	}

	if prevInString != 0 || state != stDone {
		return nil, "", fastFallback
	}

	// Single VZEROUPPER before all bulk memmove/alloc work.
	archsimd.ClearAVXUpperBits()
	return emitNDJSONArray(dst, src, wantStr, &ends, count, tailStart)

callKeiserStrND:
	{
		endPos, kind := scanStringBodyKeiserAVX2(sub, 1, blockStart, prevEscaped, prevHigh)
		if kind != strClosed {
			return nil, "", fastFallback
		}
		prevInString = 0
		prevEscaped = 0
		prevHigh = 0
		prevWasScalar = 0
		blockStart = endPos
		goto loadConsts
	}

callStage1UTF8ND:
	{
		if !validateUTF8Keiser64(base, blockStart, 0) {
			return nil, "", fastFallback
		}
		utf8CheckedPos = blockStart
		goto loadConsts
	}
}

//go:noinline
func emitNDJSONArray(dst, src []byte, wantStr bool, ends *[1024]int, count, tailStart int) ([]byte, string, fastScanStatus) {
	n := len(src)
	needed := n + count + 4
	var out []byte
	var outPos int
	if dst == nil {
		out = make([]byte, needed)
	} else {
		oldLen := len(dst)
		if cap(dst)-oldLen < needed {
			dst = slices.Grow(dst, needed)
		}
		out = dst[:oldLen+needed]
		outPos = oldLen
	}

	out[outPos] = '['
	out[outPos+1] = '\n'
	outPos += 2
	prev := 0
	limit := min(count, len(ends))
	for k := range limit {
		end := ends[k]
		outPos += copy(out[outPos:], src[prev:end])
		out[outPos] = ','
		outPos++
		prev = end
	}
	if count > len(ends) {
		cur := tailStart
		for cur < n {
			valEnd := scanNDJSONOverflowValueEnd(src, cur)
			next := skipWS(src, valEnd)
			if next == n {
				break
			}
			outPos += copy(out[outPos:], src[prev:valEnd])
			out[outPos] = ','
			outPos++
			prev = valEnd
			cur = next
		}
		archsimd.ClearAVXUpperBits()
	}
	outPos += copy(out[outPos:], src[prev:n])
	out[outPos] = '\n'
	out[outPos+1] = ']'
	if wantStr {
		//nolint:gosec // out is freshly allocated when wantStr is true (dst == nil)
		return nil, unsafe.String(unsafe.SliceData(out), len(out)), fastRepaired
	}
	return out, "", fastRepaired
}

// scanNDJSONOverflowValueEnd finds the end byte of an already-validated JSON value at src[i].
func scanNDJSONOverflowValueEnd(src []byte, i int) int {
	if valEnd := scanOneValidValue(src, i, 64); valEnd >= 0 {
		return valEnd
	}
	n := len(src)
	d := 0
	for i < n {
		switch src[i] {
		case '"':
			pos, _ := scanValidStringOrEOF(src, i)
			i = pos
			if d == 0 {
				return i
			}
			continue
		case '{', '[':
			d++
		case '}', ']':
			d--
			if d == 0 {
				return i + 1
			}
		default:
			if d == 0 {
				for i < n && !scalarTerm[src[i]] {
					i++
				}
				return i
			}
		}
		i++
	}
	return n
}
