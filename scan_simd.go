//go:build amd64 && goexperiment.simd

package jsonmend

import (
	"math/bits"
	"simd/archsimd"
	"unsafe"
)

type numArrayStatus uint8

const (
	numArrInvalid numArrayStatus = iota
	numArrClosed
	numArrNeedValue
	numArrTruncatedZero
	numArrTruncatedWS
	numArrTruncatedComma
)

var (
	hasAVX2 = archsimd.X86.AVX2()

	vec20 = [32]int8{
		0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20,
		0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20,
		0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20,
		0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20,
	}
	vecQuote = [32]int8{
		'"', '"', '"', '"', '"', '"', '"', '"',
		'"', '"', '"', '"', '"', '"', '"', '"',
		'"', '"', '"', '"', '"', '"', '"', '"',
		'"', '"', '"', '"', '"', '"', '"', '"',
	}
	vecBackslash = [32]int8{
		'\\', '\\', '\\', '\\', '\\', '\\', '\\', '\\',
		'\\', '\\', '\\', '\\', '\\', '\\', '\\', '\\',
		'\\', '\\', '\\', '\\', '\\', '\\', '\\', '\\',
		'\\', '\\', '\\', '\\', '\\', '\\', '\\', '\\',
	}
	vecSingle = [32]int8{
		'\'', '\'', '\'', '\'', '\'', '\'', '\'', '\'',
		'\'', '\'', '\'', '\'', '\'', '\'', '\'', '\'',
		'\'', '\'', '\'', '\'', '\'', '\'', '\'', '\'',
		'\'', '\'', '\'', '\'', '\'', '\'', '\'', '\'',
	}
	vecSpace = [32]int8{
		' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ',
		' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ',
		' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ',
		' ', ' ', ' ', ' ', ' ', ' ', ' ', ' ',
	}
	vecComma = [32]int8{
		',', ',', ',', ',', ',', ',', ',', ',',
		',', ',', ',', ',', ',', ',', ',', ',',
		',', ',', ',', ',', ',', ',', ',', ',',
		',', ',', ',', ',', ',', ',', ',', ',',
	}
	vecLBrace = [32]int8{
		'{', '{', '{', '{', '{', '{', '{', '{',
		'{', '{', '{', '{', '{', '{', '{', '{',
		'{', '{', '{', '{', '{', '{', '{', '{',
		'{', '{', '{', '{', '{', '{', '{', '{',
	}
	vecLBrack = [32]int8{
		'[', '[', '[', '[', '[', '[', '[', '[',
		'[', '[', '[', '[', '[', '[', '[', '[',
		'[', '[', '[', '[', '[', '[', '[', '[',
		'[', '[', '[', '[', '[', '[', '[', '[',
	}
	vecLParen = [32]int8{
		'(', '(', '(', '(', '(', '(', '(', '(',
		'(', '(', '(', '(', '(', '(', '(', '(',
		'(', '(', '(', '(', '(', '(', '(', '(',
		'(', '(', '(', '(', '(', '(', '(', '(',
	}
	vecRBrack = [32]int8{
		']', ']', ']', ']', ']', ']', ']', ']',
		']', ']', ']', ']', ']', ']', ']', ']',
		']', ']', ']', ']', ']', ']', ']', ']',
		']', ']', ']', ']', ']', ']', ']', ']',
	}

	vec03 = [32]uint8{
		0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03,
		0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03,
		0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03,
		0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03, 0x03,
	}
	vec80 = [32]uint8{
		0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80,
		0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80,
		0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80,
		0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80,
	}
	vecDF = [32]uint8{
		0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF,
		0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF,
		0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF,
		0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF, 0xDF,
	}
	vecEF = [32]uint8{
		0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF,
		0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF,
		0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF,
		0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF, 0xEF,
	}

	// Keiser & Lemire (2021) UTF-8 lookup tables (duplicated across both 128-bit lanes).
	vecUTF8T1 = [32]uint8{
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x80, 0x80, 0x80, 0x80, 0x11, 0x01, 0x0D, 0x61,
		0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x80, 0x80, 0x80, 0x80, 0x11, 0x01, 0x0D, 0x61,
	}
	vecUTF8T2 = [32]uint8{
		0xB7, 0x93, 0x83, 0x83, 0xC3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xEB, 0xE3, 0xE3,
		0xB7, 0x93, 0x83, 0x83, 0xC3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xE3, 0xEB, 0xE3, 0xE3,
	}
	vecUTF8T3 = [32]uint8{
		0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0xB6, 0xD6, 0xDA, 0xDA, 0x01, 0x01, 0x01, 0x01,
		0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0xB6, 0xD6, 0xDA, 0xDA, 0x01, 0x01, 0x01, 0x01,
	}

	// Number-array classifier tables: 1..9=0x01, 0=0x02, .=0x04, -=0x08, ,=0x10, [=0x20, ]=0x40.
	vecNumHi = [32]uint8{
		0x00, 0x00, 0x1C, 0x03, 0x00, 0x60, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x1C, 0x03, 0x00, 0x60, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	vecNumLo = [32]uint8{
		0x02, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x00, 0x20, 0x10, 0x48, 0x04, 0x00,
		0x02, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x01, 0x00, 0x20, 0x10, 0x48, 0x04, 0x00,
	}

	// Number-array forbidden-next matrices indexed by prev class (low nibble and >>4).
	vecForbidLo = [32]uint8{
		0x00, 0x28, 0x28, 0x00, 0x7C, 0x74, 0x00, 0x00, 0x7C, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x28, 0x28, 0x00, 0x7C, 0x74, 0x00, 0x00, 0x7C, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	vecForbidHi = [32]uint8{
		0x00, 0x54, 0x14, 0x00, 0x2F, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x54, 0x14, 0x00, 0x2F, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	// Bracket weights indexed by cls>>4: '[' (0x20->2)=1, ']' (0x40->4)=128.
	vecBrWeight = [32]uint8{
		0x00, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}

	// Rare number-array bytes: {ws (\t\n\r ' '), +, e/E}.
	vecRareHi = [32]uint8{
		0x01, 0x00, 0x06, 0x00, 0x08, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x01, 0x00, 0x06, 0x00, 0x08, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	vecRareLo = [32]uint8{
		0x02, 0x00, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0x00, 0x01, 0x01, 0x04, 0x00, 0x01, 0x00, 0x00,
		0x02, 0x00, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0x00, 0x01, 0x01, 0x04, 0x00, 0x01, 0x00, 0x00,
	}

	// Precomputed prevCls vectors so carryToPrevCls loads via pure VEX VMOVDQU (0 stack MOVUPS).
	vecCarryPrevCls [10][32]int8
)

func init() {
	vecCarryPrevCls[0][31] = 0x20
	vecCarryPrevCls[1][31] = 0x10
	vecCarryPrevCls[2][31] = 0x40
	vecCarryPrevCls[3][31] = 0x05
	vecCarryPrevCls[4][30], vecCarryPrevCls[4][31] = 0x10, 0x08
	vecCarryPrevCls[5][30], vecCarryPrevCls[5][31] = 0x05, 0x08
	vecCarryPrevCls[6][30], vecCarryPrevCls[6][31] = 0x01, 0x04
	vecCarryPrevCls[7][29], vecCarryPrevCls[7][30], vecCarryPrevCls[7][31] = 0x10, 0x08, 0x02
	vecCarryPrevCls[8][30], vecCarryPrevCls[8][31] = 0x10, 0x02
	vecCarryPrevCls[9][31] = 0x01
}

func clearAVXUpperBits() {
	if hasAVX2 {
		archsimd.ClearAVXUpperBits()
	}
}

func byteAt(base unsafe.Pointer, idx int) byte {
	//nolint:gosec // caller proves 0 <= idx < len(src)
	return *(*byte)(unsafe.Add(base, idx))
}

func u32At(base unsafe.Pointer, idx int) uint32 {
	//nolint:gosec // caller proves 0 <= idx && idx+4 <= len(src) on little-endian amd64
	return *(*uint32)(unsafe.Add(base, idx))
}

func u64At(base unsafe.Pointer, idx int) uint64 {
	//nolint:gosec // caller proves 0 <= idx && idx+8 <= len(src) on little-endian amd64
	return *(*uint64)(unsafe.Add(base, idx))
}

// popcnt64 computes population count without bits.OnesCount64 runtime calls on GOAMD64=v1.
func popcnt64(x uint64) int {
	x -= (x >> 1) & 0x5555555555555555
	x = (x & 0x3333333333333333) + ((x >> 2) & 0x3333333333333333)
	x = (x + (x >> 4)) & 0x0f0f0f0f0f0f0f0f
	return int((x * 0x0101010101010101) >> 56)
}

// validateOneUTF8Rune validates one multi-byte UTF-8 rune starting at src[pos] (pos < n)
// and returns the index immediately after the rune, or -1 if invalid or incomplete.
func validateOneUTF8Rune(src []byte, pos, n int) int {
	b := src[pos]
	if b >= 0xC2 && b <= 0xDF {
		if pos+1 >= n || src[pos+1]&0xC0 != 0x80 {
			return -1
		}
		return pos + 2
	}
	if b >= 0xE0 && b <= 0xEF {
		if pos+2 >= n {
			return -1
		}
		b1, b2 := src[pos+1], src[pos+2]
		if (b1^0x80)|(b2^0x80) >= 0x40 || (b == 0xE0 && b1 < 0xA0) || (b == 0xED && b1 > 0x9F) {
			return -1
		}
		return pos + 3
	}
	if b >= 0xF0 && b <= 0xF4 {
		if pos+3 >= n {
			return -1
		}
		b1, b2, b3 := src[pos+1], src[pos+2], src[pos+3]
		if (b1^0x80)|(b2^0x80)|(b3^0x80) >= 0x40 || (b == 0xF0 && b1 < 0x90) || (b == 0xF4 && b1 > 0x8F) {
			return -1
		}
		return pos + 4
	}
	return -1
}

// utf8ValidTail4 checks that a truncated string body src[strBodyStart:end] does not end
// with an incomplete or invalid multi-byte UTF-8 sequence.
func utf8ValidTail4(src []byte, strBodyStart, end int) bool {
	if end <= strBodyStart {
		return true
	}
	p := end - 1
	if src[p] < 0x80 {
		return true
	}
	limit := max(strBodyStart, end-4)
	for p > limit && src[p]&0xC0 == 0x80 {
		p--
	}
	for p < end {
		if src[p] < 0x80 {
			p++
			continue
		}
		next := validateOneUTF8Rune(src, p, end)
		if next < 0 {
			return false
		}
		p = next
	}
	return true
}

// validateUTF8Keiser64 runs the branchless Keiser-Lemire 64B AVX2 UTF-8 validator on
// src[blockStart : blockStart+64], incorporating the previous 3 bytes when prevHigh != 0.
//
//go:noinline
func validateUTF8Keiser64(base unsafe.Pointer, blockStart int, prevHigh uint64) bool {
	//nolint:gosec // caller proves blockStart+64 <= len(src)
	v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart)))
	//nolint:gosec // caller proves blockStart+64 <= len(src)
	v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart+32)))
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	vZero := v0F.Xor(v0F)
	prevVec := vZero
	if prevHigh != 0 {
		//nolint:gosec // prevHigh != 0 implies at least one 64B block preceded blockStart (blockStart >= 32)
		prevVec = archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, blockStart-32)))
	}
	vT1 := archsimd.LoadUint8x32Array(&vecUTF8T1).AsInt8x32()
	vT2 := archsimd.LoadUint8x32Array(&vecUTF8T2).AsInt8x32()
	vT3 := archsimd.LoadUint8x32Array(&vecUTF8T3).AsInt8x32()
	vDF := archsimd.LoadUint8x32Array(&vecDF)
	vEF := archsimd.LoadUint8x32Array(&vecEF)
	v80 := archsimd.LoadUint8x32Array(&vec80).AsInt8x32()

	hi0 := v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
	phcl0 := prevVec.AsUint8x32().ConcatPermute128Scalars(1, 2, v0.AsUint8x32())
	p1_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 15).AsInt8x32()
	p2_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 14)
	p3_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 13)
	err0 := vT1.PermuteOrZeroGrouped(p1_0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)).
		And(vT2.PermuteOrZeroGrouped(p1_0.And(v0F))).
		And(vT3.PermuteOrZeroGrouped(hi0)).
		Xor(v80.AndNot(p2_0.SubSaturated(vDF).Or(p3_0.SubSaturated(vEF)).AsInt8x32().Equal(vZero).ToInt8x32()))

	hi1 := v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
	phcl1 := v0.AsUint8x32().ConcatPermute128Scalars(1, 2, v1.AsUint8x32())
	p1_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 15).AsInt8x32()
	p2_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 14)
	p3_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 13)
	err1 := vT1.PermuteOrZeroGrouped(p1_1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)).
		And(vT2.PermuteOrZeroGrouped(p1_1.And(v0F))).
		And(vT3.PermuteOrZeroGrouped(hi1)).
		Xor(v80.AndNot(p2_1.SubSaturated(vDF).Or(p3_1.SubSaturated(vEF)).AsInt8x32().Equal(vZero).ToInt8x32()))

	return err0.Or(err1).IsZero()
}

// scanStringBodyKeiserAVX2 scans an already-opened double-quoted string body starting at
// src[i] using a zero-spill 64B Keiser-Lemire AVX2 UTF-8 + odd-even backslash loop.
// Returns (posAfterCloseQuoteOrTruncEnd, strScanKind).
//
//go:noinline
func scanStringBodyKeiserAVX2(src []byte, start, i int, prevWasBS, prevHigh uint64) (int, strScanKind) {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit i+64 <= n checks
	base := unsafe.Pointer(unsafe.SliceData(src))

	var (
		cEsc    uint64
		cNextBS uint64
		cNextHi uint64
		cUnescQ uint64
	)

loadConsts:
	// Pin the 8 Keiser-Lemire UTF-8 vectors in YMM registers; load vecQuote/vecBackslash/vec20
	// transiently at the top of each 64B iteration so peak YMM pressure is 14 <= 16 (zero spills).
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	vZero := v0F.Xor(v0F)
	vT1 := archsimd.LoadUint8x32Array(&vecUTF8T1).AsInt8x32()
	vT2 := archsimd.LoadUint8x32Array(&vecUTF8T2).AsInt8x32()
	vT3 := archsimd.LoadUint8x32Array(&vecUTF8T3).AsInt8x32()
	vDF := archsimd.LoadUint8x32Array(&vecDF)
	vEF := archsimd.LoadUint8x32Array(&vecEF)
	v80 := archsimd.LoadUint8x32Array(&vec80).AsInt8x32()

	for i+64 <= n {
		//nolint:gosec // bounded by i+64 <= n
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
		//nolint:gosec // bounded by i+64 <= n
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i+32)))

		vQ := archsimd.LoadInt8x32Array(&vecQuote)
		qMask := uint64(v0.Equal(vQ).ToBits()) | (uint64(v1.Equal(vQ).ToBits()) << 32)
		vB := archsimd.LoadInt8x32Array(&vecBackslash)
		bsMask := uint64(v0.Equal(vB).ToBits()) | (uint64(v1.Equal(vB).ToBits()) << 32)
		v20 := archsimd.LoadInt8x32Array(&vec20)
		lt20OrNeg := uint64(v20.Greater(v0).ToBits()) | (uint64(v20.Greater(v1).ToBits()) << 32)
		nonASCII := uint64(vZero.Greater(v0).ToBits()) | (uint64(vZero.Greater(v1).ToBits()) << 32)
		ctrlMask := lt20OrNeg &^ nonASCII

		var escaped, nextPrevWasBS uint64
		if (bsMask | prevWasBS) != 0 {
			if prevWasBS == 0 && (bsMask&(bsMask<<1)) == 0 {
				escaped = bsMask << 1
				nextPrevWasBS = bsMask >> 63
			} else {
				pe := bsMask &^ prevWasBS
				starts := pe &^ (pe << 1)
				evenSeries := pe + (starts & evenBits)
				oddRuns := evenSeries & pe
				escaped = ((evenSeries ^ pe) & oddBits) | ((oddRuns << 1) & evenBits) | prevWasBS
				nextPrevWasBS = oddRuns >> 63
			}
		}

		unescQ := qMask &^ escaped
		var utf8Err uint64
		if (nonASCII | prevHigh) != 0 {
			prevVec := vZero
			if prevHigh != 0 {
				//nolint:gosec // prevHigh != 0 implies i >= 32
				prevVec = archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i-32)))
			}
			hi0 := v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
			phcl0 := prevVec.AsUint8x32().ConcatPermute128Scalars(1, 2, v0.AsUint8x32())
			p1_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 15).AsInt8x32()
			p2_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 14)
			p3_0 := v0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 13)
			err0 := vT1.PermuteOrZeroGrouped(p1_0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)).
				And(vT2.PermuteOrZeroGrouped(p1_0.And(v0F))).
				And(vT3.PermuteOrZeroGrouped(hi0)).
				Xor(v80.AndNot(p2_0.SubSaturated(vDF).Or(p3_0.SubSaturated(vEF)).AsInt8x32().Equal(vZero).ToInt8x32()))

			hi1 := v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
			phcl1 := v0.AsUint8x32().ConcatPermute128Scalars(1, 2, v1.AsUint8x32())
			p1_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 15).AsInt8x32()
			p2_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 14)
			p3_1 := v1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 13)
			err1 := vT1.PermuteOrZeroGrouped(p1_1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)).
				And(vT2.PermuteOrZeroGrouped(p1_1.And(v0F))).
				And(vT3.PermuteOrZeroGrouped(hi1)).
				Xor(v80.AndNot(p2_1.SubSaturated(vDF).Or(p3_1.SubSaturated(vEF)).AsInt8x32().Equal(vZero).ToInt8x32()))

			if !err0.Or(err1).IsZero() {
				utf8Err = uint64(^err0.Equal(vZero).ToBits()) | (uint64(^err1.Equal(vZero).ToBits()) << 32)
			}
		}

		if unescQ != 0 {
			tzQ := bits.TrailingZeros64(unescQ)
			beforeMask := (uint64(1) << uint(tzQ&63)) - 1
			inclMask := (uint64(2) << uint(tzQ&63)) - 1
			if (ctrlMask&beforeMask) != 0 || (utf8Err&inclMask) != 0 {
				return -1, strInvalid
			}
			if m := escaped & beforeMask; m != 0 {
				for m != 0 {
					tz := bits.TrailingZeros64(m)
					m &= m - 1
					if extraFlags[byteAt(base, i+tz)]&flagValidEscape == 0 {
						cEsc = escaped & beforeMask
						cUnescQ = uint64(tzQ + 1)
						goto checkCloseEsc
					}
				}
			}
			return i + tzQ + 1, strClosed
		}

		if (ctrlMask | utf8Err) != 0 {
			return -1, strInvalid
		}
		if escaped != 0 {
			for m := escaped; m != 0; {
				tz := bits.TrailingZeros64(m)
				m &= m - 1
				if extraFlags[byteAt(base, i+tz)]&flagValidEscape == 0 {
					cEsc = escaped
					cNextBS = nextPrevWasBS
					cNextHi = nonASCII >> 63
					goto checkEsc
				}
			}
		}

		prevWasBS = nextPrevWasBS
		prevHigh = nonASCII >> 63
		i += 64
	}

	if prevWasBS != 0 {
		i--
	} else if prevHigh != 0 && i > start {
		for k := 0; k < 3 && i > start && src[i-1]&0xC0 == 0x80; k++ {
			i--
		}
		if i > start && src[i-1] >= 0x80 {
			i--
		}
	}
	return scanValidStringTailAVX2(src, i)

checkCloseEsc:
	if pos, kind, ok := validateStrEscapes(src, i, cEsc, false); !ok {
		return pos, kind
	}
	return i + int(cUnescQ), strClosed

checkEsc:
	if pos, kind, ok := validateStrEscapes(src, i, cEsc, true); !ok {
		return pos, kind
	}
	prevWasBS = cNextBS
	prevHigh = cNextHi
	i += 64
	goto loadConsts
}

func validateStrEscapes(src []byte, i int, mask uint64, allowTrunc bool) (int, strScanKind, bool) {
	n := len(src)
	for mask != 0 {
		tz := bits.TrailingZeros64(mask)
		mask &= mask - 1
		pos := i + tz
		esc := src[pos]
		if extraFlags[esc]&flagValidEscape != 0 {
			continue
		}
		if esc != 'u' {
			return -1, strInvalid, false
		}
		if pos+4 < n {
			if charFlags[src[pos+1]]&flagHex == 0 ||
				charFlags[src[pos+2]]&flagHex == 0 ||
				charFlags[src[pos+3]]&flagHex == 0 ||
				charFlags[src[pos+4]]&flagHex == 0 {
				return -1, strInvalid, false
			}
		} else if !allowTrunc {
			return -1, strInvalid, false
		} else {
			for j := pos + 1; j < n; j++ {
				if charFlags[src[j]]&flagHex == 0 {
					return -1, strInvalid, false
				}
			}
			return pos - 1, strTruncated, false
		}
	}
	return 0, 0, true
}

func scanValidStringOrEOF(src []byte, i int) (int, strScanKind) {
	n := len(src)
	if !hasAVX2 {
		return scanValidStringOrEOFSWAR(src, i)
	}
	i++
	start := i
	if i+32 <= n {
		//nolint:gosec // bounded by i+32 <= n
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(src)), i)))
		vQ := archsimd.LoadInt8x32Array(&vecQuote)
		vB := archsimd.LoadInt8x32Array(&vecBackslash)
		v20 := archsimd.LoadInt8x32Array(&vec20)
		q0 := v0.Equal(vQ).ToBits()
		b0 := v0.Equal(vB).ToBits()
		lt0 := v20.Greater(v0).ToBits()
		if q0 != 0 {
			tzQ := bits.TrailingZeros32(q0)
			if (b0|lt0)&((uint32(1)<<uint(tzQ))-1) == 0 {
				return i + tzQ + 1, strClosed
			}
		} else if (b0 | lt0) == 0 {
			i += 32
			if i+64 <= n {
				return scanStringBodyKeiserAVX2(src, start, i, 0, 0)
			}
			return scanValidStringTailAVX2(src, i)
		}
		return scanValidStringSpecial32(src, start, i, q0|b0|lt0)
	}
	return scanValidStringTailAVX2(src, i)
}

//go:noinline
func scanValidStringSpecial32(src []byte, start, i int, mask uint32) (int, strScanKind) {
	n := len(src)
	handled := true
	for mask != 0 {
		tz := bits.TrailingZeros32(mask)
		pos := i + tz
		b := src[pos]
		if b == '"' {
			return pos + 1, strClosed
		}
		if b == '\\' {
			if tz <= 29 && extraFlags[src[pos+1]]&flagValidEscape != 0 {
				mask &= ^uint32(0) << uint(tz+2)
				continue
			}
			i = pos
			handled = false
			break
		}
		if b >= 0xC2 && b <= 0xDF {
			if tz <= 29 && src[pos+1]&0xC0 == 0x80 {
				mask &= ^uint32(0) << uint(tz+2)
				continue
			}
			i = pos
			handled = false
			break
		}
		if b < 0x20 {
			return -1, strInvalid
		}
		i = pos
		handled = false
		break
	}
	if handled {
		i += 32
	}
	if i+64 <= n {
		return scanStringBodyKeiserAVX2(src, start, i, 0, 0)
	}
	return scanValidStringTailAVX2(src, i)
}

//go:noinline
func scanValidStringTailAVX2(src []byte, i int) (int, strScanKind) {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c01 := swarOne8
	c80 := swarHigh8

	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	for {
		for i+32 <= n {
			//nolint:gosec // bounded by i+32 <= n
			v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
			mask := v20.Greater(v).Or(v.Equal(vQ)).Or(v.Equal(vB)).ToBits()
			for mask != 0 {
				tz := bits.TrailingZeros32(mask)
				pos := i + tz
				b := src[pos]
				if b == '"' {
					return pos + 1, strClosed
				}
				if b == '\\' {
					if tz <= 29 && extraFlags[src[pos+1]]&flagValidEscape != 0 {
						mask &= ^uint32(0) << uint(tz+2)
						continue
					}
					i = pos
					goto handleSpecial
				}
				if b >= 0xC2 && b <= 0xDF {
					if tz <= 29 && src[pos+1]&0xC0 == 0x80 {
						mask &= ^uint32(0) << uint(tz+2)
						continue
					}
					i = pos
					goto handleSpecial
				}
				i = pos
				goto handleSpecial
			}
			i += 32
		}
		for i+8 <= n {
			w := u64At(base, i)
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
				if (b1^0x80)|(b2^0x80) >= 0x40 || (b == 0xE0 && b1 < 0xA0) || (b == 0xED && b1 > 0x9F) {
					return -1, strInvalid
				}
				i += 3
			} else if b >= 0xF0 && b <= 0xF4 {
				if i+3 >= n {
					return -1, strInvalid
				}
				b1, b2, b3 := src[i+1], src[i+2], src[i+3]
				if (b1^0x80)|(b2^0x80)|(b3^0x80) >= 0x40 || (b == 0xF0 && b1 < 0x90) || (b == 0xF4 && b1 > 0x8F) {
					return -1, strInvalid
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

// scanDoubleStringRepair scans a double-quoted string for repairInto where append/memmove
// runs immediately after. Short strings finish in 9-op hoisted SWAR without dirtying YMMs.
func scanDoubleStringRepair(src []byte, i int) (int, strScanKind) {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	p := i + 1
	if hasAVX2 && p+56 <= n {
		c20 := swarSpace8
		c22 := swarQuote8
		c5c := swarBack8
		c01 := swarOne8
		c80 := swarHigh8
		for k := 0; k < 3; k++ {
			w := u64At(base, p)
			bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01)) & c80
			if bad != 0 {
				pos := p + (bits.TrailingZeros64(bad) >> 3)
				if src[pos] == '"' {
					return pos + 1, strClosed
				}
				return scanValidStringOrEOFSWAR(src, i)
			}
			p += 8
		}
		pos, kind := scanValidStringOrEOF(src, p-1)
		archsimd.ClearAVXUpperBits()
		return pos, kind
	}
	return scanValidStringOrEOFSWAR(src, i)
}

func scanSingleStringFast(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	p := i + 1
	if !hasAVX2 || p+56 > n {
		return scanSingleStringFastSWAR(src, i)
	}
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c27 := swarTick8
	c01 := swarOne8
	c80 := swarHigh8
	for k := 0; k < 3; k++ {
		w := u64At(base, p)
		bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01) | ((w ^ c27) - c01)) & c80
		if bad != 0 {
			pos := p + (bits.TrailingZeros64(bad) >> 3)
			if src[pos] == '\'' {
				return pos
			}
			return scanSingleStringFastSWAR(src, i)
		}
		p += 8
	}
	res := scanSingleStringFastAVX2(src, p)
	archsimd.ClearAVXUpperBits()
	return res
}

func scanSingleStringFastAVX2(src []byte, i int) int {
	n := len(src)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c27 := swarTick8
	c01 := swarOne8
	c80 := swarHigh8

	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	vS := archsimd.LoadInt8x32Array(&vecSingle)

	for {
		for i+32 <= n {
			//nolint:gosec // bounded by i+32 <= n
			v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
			mask := v20.Greater(v).Or(v.Equal(vQ)).Or(v.Equal(vB)).Or(v.Equal(vS)).ToBits()
			for mask != 0 {
				tz := bits.TrailingZeros32(mask)
				pos := i + tz
				b := src[pos]
				if b == '\'' {
					return pos
				}
				if b == '\\' {
					if tz <= 29 && extraFlags[src[pos+1]]&flagValidEscape != 0 {
						mask &= ^uint32(0) << uint(tz+2)
						continue
					}
					i = pos
					goto handleSpecial
				}
				if b >= 0xC2 && b <= 0xDF {
					if tz <= 29 && src[pos+1]&0xC0 == 0x80 {
						mask &= ^uint32(0) << uint(tz+2)
						continue
					}
					i = pos
					goto handleSpecial
				}
				i = pos
				goto handleSpecial
			}
			i += 32
		}
		for i+8 <= n {
			w := u64At(base, i)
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
				if (b1^0x80)|(b2^0x80) >= 0x40 || (b == 0xE0 && b1 < 0xA0) || (b == 0xED && b1 > 0x9F) {
					return -1
				}
				i += 3
			} else if b >= 0xF0 && b <= 0xF4 {
				if i+3 >= n {
					return -1
				}
				b1, b2, b3 := src[i+1], src[i+2], src[i+3]
				if (b1^0x80)|(b2^0x80)|(b3^0x80) >= 0x40 || (b == 0xF0 && b1 < 0x90) || (b == 0xF4 && b1 > 0x8F) {
					return -1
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

func scanSafeDoubleASCII(src []byte, i int) int {
	n := len(src)
	if !hasAVX2 || i+48 > n {
		return scanSafeDoubleASCIISWAR(src, i)
	}
	//nolint:gosec // read-only base pointer bounded by i+48 <= len(src)
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c01 := swarOne8
	c80 := swarHigh8
	for k := 0; k < 2; k++ {
		w := u64At(base, i)
		bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01)) & c80
		if bad != 0 {
			return i + (bits.TrailingZeros64(bad) >> 3)
		}
		i += 8
	}
	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	for i+32 <= n {
		//nolint:gosec // bounded by i+32 <= n
		v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
		mask := v20.Greater(v).Or(v.Equal(vQ)).Or(v.Equal(vB)).ToBits()
		if mask != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros32(mask)
		}
		i += 32
	}
	archsimd.ClearAVXUpperBits()
	return scanSafeDoubleASCIISWAR(src, i)
}

func scanSafeSingleASCII(src []byte, i int) int {
	n := len(src)
	if !hasAVX2 || i+48 > n {
		return scanSafeSingleASCIISWAR(src, i)
	}
	//nolint:gosec // read-only base pointer bounded by i+48 <= len(src)
	base := unsafe.Pointer(unsafe.SliceData(src))
	c20 := swarSpace8
	c22 := swarQuote8
	c5c := swarBack8
	c27 := swarTick8
	c01 := swarOne8
	c80 := swarHigh8
	for k := 0; k < 2; k++ {
		w := u64At(base, i)
		bad := ((w - c20) | w | ((w ^ c22) - c01) | ((w ^ c5c) - c01) | ((w ^ c27) - c01)) & c80
		if bad != 0 {
			return i + (bits.TrailingZeros64(bad) >> 3)
		}
		i += 8
	}
	v20 := archsimd.LoadInt8x32Array(&vec20)
	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	vS := archsimd.LoadInt8x32Array(&vecSingle)
	for i+32 <= n {
		//nolint:gosec // bounded by i+32 <= n
		v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
		mask := v20.Greater(v).Or(v.Equal(vQ)).Or(v.Equal(vB)).Or(v.Equal(vS)).ToBits()
		if mask != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros32(mask)
		}
		i += 32
	}
	archsimd.ClearAVXUpperBits()
	return scanSafeSingleASCIISWAR(src, i)
}

func skipWSSlow(src []byte, i int) int {
	n := len(src)
	if !hasAVX2 {
		return skipWSSlowSWAR(src, i)
	}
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
			if i+8 <= n {
				diff := u64At(base, i) ^ sp
				if diff != 0 {
					i += bits.TrailingZeros64(diff) >> 3
					goto afterSpaces
				}
				i += 8
				if i+32 <= n {
					vSp := archsimd.LoadInt8x32Array(&vecSpace)
					for i+32 <= n {
						//nolint:gosec // bounded by i+32 <= n
						v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
						mask := ^v.Equal(vSp).ToBits()
						if mask != 0 {
							i += bits.TrailingZeros32(mask)
							goto afterSpaces
						}
						i += 32
					}
				}
				for i+8 <= n {
					diff := u64At(base, i) ^ sp
					if diff != 0 {
						i += bits.TrailingZeros64(diff) >> 3
						goto afterSpaces
					}
					i += 8
				}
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

func canBulkCommitPrefixArch(prefix []byte, maxDepth int) (int, bool) {
	if !hasAVX2 || maxDepth <= 128 || len(prefix) < 64 {
		return canBulkCommitPrefixScalar(prefix, maxDepth)
	}
	n := len(prefix)
	//nolint:gosec // read-only base pointer bounded by explicit length checks below
	base := unsafe.Pointer(unsafe.SliceData(prefix))

	vQ := archsimd.LoadInt8x32Array(&vecQuote)
	vB := archsimd.LoadInt8x32Array(&vecBackslash)
	vC := archsimd.LoadInt8x32Array(&vecComma)
	vLB := archsimd.LoadInt8x32Array(&vecLBrace)
	vLS := archsimd.LoadInt8x32Array(&vecLBrack)
	vLP := archsimd.LoadInt8x32Array(&vecLParen)

	i := 0
	for i < n {
		for i+32 <= n {
			//nolint:gosec // bounded by i+32 <= n
			v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
			m := v.Equal(vQ).Or(v.Equal(vC)).ToBits()
			if m == 0 {
				i += 32
				continue
			}
			for m != 0 {
				tz := bits.TrailingZeros32(m)
				pos := i + tz
				if byteAt(base, pos) == ',' {
					if pos > 0 && byteAt(base, pos-1) <= ' ' {
						archsimd.ClearAVXUpperBits()
						return 0, false
					}
					m &= m - 1
					continue
				}
				i = pos + 1
				goto inStr
			}
			i += 32
		}
		for i < n {
			b := byteAt(base, i)
			if b == ',' {
				if i > 0 && byteAt(base, i-1) <= ' ' {
					archsimd.ClearAVXUpperBits()
					return 0, false
				}
				i++
				continue
			}
			if b == '"' {
				i++
				goto inStr
			}
			i++
		}
		break

	inStr:
		hasOpenBracket := false
		for i+32 <= n {
			//nolint:gosec // bounded by i+32 <= n
			v := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
			m := v.Equal(vQ).Or(v.Equal(vB)).Or(v.Equal(vLB)).Or(v.Equal(vLS)).Or(v.Equal(vLP)).ToBits()
			if m == 0 {
				i += 32
				continue
			}
			for m != 0 {
				tz := bits.TrailingZeros32(m)
				pos := i + tz
				c := byteAt(base, pos)
				if c == '"' {
					if hasOpenBracket {
						after := pos + 1
						if after >= n || (byteAt(base, after) != ',' && byteAt(base, after) != ':') {
							archsimd.ClearAVXUpperBits()
							return 0, false
						}
					}
					i = pos + 1
					goto outStr
				}
				if c == '\\' {
					if tz <= 29 {
						m &= ^uint32(0) << uint(tz+2)
						continue
					}
					i = pos + 2
					goto inStrLoopNext
				}
				hasOpenBracket = true
				m &= m - 1
			}
			i += 32
		inStrLoopNext:
		}
		for i < n {
			c := byteAt(base, i)
			if c == '"' {
				if hasOpenBracket {
					after := i + 1
					if after >= n || (byteAt(base, after) != ',' && byteAt(base, after) != ':') {
						archsimd.ClearAVXUpperBits()
						return 0, false
					}
				}
				i++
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
	outStr:
	}

	archsimd.ClearAVXUpperBits()
	return 128, true
}

const (
	numTailAfterLBR uint8 = iota
	numTailAfterComma
	numTailAfterValue
)

// scanNumberArrayFast validates a nested RFC 8259 numeric array starting at src[i]
// (immediately after an opening '[' at baseDepth >= 1) using a 64B bit-parallel
// VPSHUFB 49-pair adjacency DFA + VPSADBW bracket-depth accumulator.
//
//go:noinline
func scanNumberArrayFast(src []byte, i, baseDepth, maxDepth int, allowTrunc bool) (endPos, endDepth, maxDepthSeen int, status numArrayStatus) {
	n := len(src)
	relDepth := 0
	maxRel := 0
	availDepth := maxDepth - baseDepth

	var carry uint64 = 1
	fastBase := i
	fastCarry := carryToFastCarry(carry)
	var pendDot, pendExp uint64

	//nolint:gosec // read-only base pointer bounded by explicit i+64 <= len(src)
	base := unsafe.Pointer(unsafe.SliceData(src))

loadConsts:
	prevIdx := carryToPrevIdx(carry)
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	vZero := v0F.Xor(v0F)
	vNumHi := archsimd.LoadUint8x32Array(&vecNumHi).AsInt8x32()
	vNumLo := archsimd.LoadUint8x32Array(&vecNumLo).AsInt8x32()
	vForbidLo := archsimd.LoadUint8x32Array(&vecForbidLo).AsInt8x32()
	vForbidHi := archsimd.LoadUint8x32Array(&vecForbidHi).AsInt8x32()
	vBrW := archsimd.LoadUint8x32Array(&vecBrWeight).AsInt8x32()
	prevCls := archsimd.LoadInt8x32Array(&vecCarryPrevCls[prevIdx])

	for i+64 <= n {
		//nolint:gosec // bounded by i+64 <= n
		v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
		hi0 := v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		cls0 := vNumLo.PermuteOrZeroGrouped(v0).And(vNumHi.PermuteOrZeroGrouped(hi0))

		//nolint:gosec // bounded by i+64 <= n
		v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i+32)))
		hi1 := v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		cls1 := vNumLo.PermuteOrZeroGrouped(v1).And(vNumHi.PermuteOrZeroGrouped(hi1))

		zeroMask := uint64(cls0.Equal(vZero).ToBits()) | (uint64(cls1.Equal(vZero).ToBits()) << 32)
		if zeroMask != 0 {
			goto handleRare
		}

		phcl0 := prevCls.AsUint8x32().ConcatPermute128Scalars(1, 2, cls0.AsUint8x32())
		p1_0 := cls0.AsUint8x32().ConcatShiftBytesRightGrouped(phcl0, 15).AsInt8x32()
		p1Hi0 := p1_0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		adj0 := vForbidLo.PermuteOrZeroGrouped(p1_0).Or(vForbidHi.PermuteOrZeroGrouped(p1Hi0)).And(cls0)

		phcl1 := cls0.AsUint8x32().ConcatPermute128Scalars(1, 2, cls1.AsUint8x32())
		p1_1 := cls1.AsUint8x32().ConcatShiftBytesRightGrouped(phcl1, 15).AsInt8x32()
		p1Hi1 := p1_1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		adj1 := vForbidLo.PermuteOrZeroGrouped(p1_1).Or(vForbidHi.PermuteOrZeroGrouped(p1Hi1)).And(cls1)

		if !adj0.Or(adj1).IsZero() {
			break
		}
		prevCls = cls1

		hiCls0 := cls0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		hiCls1 := cls1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
		brSumV := vBrW.PermuteOrZeroGrouped(hiCls0).AsUint8x32().SumOf8AbsDiff(vZero.AsUint8x32()).
			Add(vBrW.PermuteOrZeroGrouped(hiCls1).AsUint8x32().SumOf8AbsDiff(vZero.AsUint8x32()))
		brLo := brSumV.GetLo().Add(brSumV.GetHi())
		brSum := brLo.GetElem(0) + brLo.GetElem(1)

		num := ^(uint64(cls0.And(v0F).Equal(vZero).ToBits()) |
			(uint64(cls1.And(v0F).Equal(vZero).ToBits()) << 32))
		dot := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) |
			(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) << 32)
		minus := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) |
			(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) << 32)
		zero := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(6).AsInt8x32()).ToBits()) |
			(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(6).AsInt8x32()).ToBits()) << 32)

		numStart := (^num << 1) | ((fastCarry >> 2) & 1)
		startMinus := minus & numStart
		leadZero := zero & (numStart | (startMinus << 1) | ((fastCarry >> 3) & 1))
		dig := num &^ (dot | minus)
		lzErr := ((leadZero << 1) | ((fastCarry >> 4) & 1)) & dig

		sumDot, nextDot := bits.Add64(num, dot, fastCarry&1)
		sumExp, nextExp := bits.Add64(num, 0, (fastCarry>>1)&1)
		if ((sumDot|^sumExp)&dot)|lzErr != 0 {
			break
		}

		if brSum != 0 {
			nOpen := int(brSum & 0x7F)
			nClose := int(brSum >> 7)
			if relDepth+nOpen > availDepth || nClose > relDepth {
				pendDot = nextDot
				pendExp = nextExp
				goto slowDepth
			}
			if relDepth+nOpen > maxRel {
				maxRel = relDepth + nOpen
			}
			relDepth += nOpen - nClose
		}

		fastCarry = nextDot |
			(nextExp << 1) |
			(((^num) >> 63) << 2) |
			((startMinus >> 63) << 3) |
			((leadZero >> 63) << 4)
		i += 64
	}

	if i > fastBase {
		carry = packNumArrayCarry(src, i, fastCarry&1, (fastCarry>>1)&1)
	}
	return scanNumberArrayTail(src, i, baseDepth, relDepth, maxRel, maxDepth, carry, allowTrunc)

handleRare:
	{
		if i > fastBase {
			carry = packNumArrayCarry(src, i, fastCarry&1, (fastCarry>>1)&1)
		}
		nextCarry, nextRel, blockMaxRel, ok := scanNumberArrayRareBlock(src, i, carry, relDepth, baseDepth, maxDepth)
		if !ok {
			return scanNumberArrayTail(src, i, baseDepth, relDepth, maxRel, maxDepth, carry, allowTrunc)
		}
		if blockMaxRel > maxRel {
			maxRel = blockMaxRel
		}
		carry = nextCarry
		fastCarry = carryToFastCarry(carry)
		relDepth = nextRel
		i += 64
		fastBase = i
		goto loadConsts
	}

slowDepth:
	{
		tmpRel, tmpMax, ok := scanNumberArraySlowDepth(src, i, relDepth, maxRel, availDepth)
		if !ok {
			if i > fastBase {
				carry = packNumArrayCarry(src, i, fastCarry&1, (fastCarry>>1)&1)
			}
			return scanNumberArrayTail(src, i, baseDepth, relDepth, maxRel, maxDepth, carry, allowTrunc)
		}
		relDepth = tmpRel
		maxRel = tmpMax
		i += 64
		carry = packNumArrayCarry(src, i, pendDot, pendExp)
		fastCarry = carryToFastCarry(carry)
		fastBase = i
		goto loadConsts
	}
}

func carryToFastCarry(carry uint64) uint64 {
	fc := (carry >> 4) & 3
	if (carry & 3) != 0 {
		fc |= 1 << 2
	}
	if (carry>>6)&1 != 0 && (carry>>9)&1 != 0 {
		fc |= 1 << 3
	}
	if (carry>>8)&1 != 0 {
		fc |= 1 << 4
	}
	return fc
}

func carryToPrevIdx(carry uint64) int {
	switch {
	case carry&1 != 0:
		return 0
	case (carry>>1)&1 != 0:
		return 1
	case (carry>>2)&1 != 0:
		return 2
	case (carry>>7)&1 != 0:
		return 3
	case (carry>>6)&1 != 0:
		if (carry>>9)&1 != 0 {
			return 4
		}
		if (carry>>5)&1 != 0 {
			return 5
		}
		return 6
	case (carry>>8)&1 != 0:
		if (carry>>9)&1 != 0 {
			return 7
		}
		return 8
	default:
		return 9
	}
}

func packNumArrayCarry(src []byte, i int, prevDot, prevExp uint64) uint64 {
	b1 := src[i-1]
	switch b1 {
	case '[':
		return 1
	case ',':
		return 1 << 1
	case ']':
		return 1 << 2
	}
	c := (1 << 3) | (prevDot << 4) | (prevExp << 5)
	switch b1 {
	case '-':
		c |= (1 << 6) | (1 << 9)
	case '.':
		c |= 1 << 6
	case '0':
		b2 := src[i-2]
		if b2 == ',' || b2 == '[' {
			c |= 1 << 8
		} else if b2 == '-' && (src[i-3] == ',' || src[i-3] == '[') {
			c |= (1 << 8) | (1 << 9)
		}
	}
	return c
}

//go:noinline
func scanNumberArraySlowDepth(src []byte, i, relDepth, maxRel, availDepth int) (int, int, bool) {
	//nolint:gosec // read-only base pointer bounded by caller i+64 <= len(src)
	base := unsafe.Pointer(unsafe.SliceData(src))
	//nolint:gosec // bounded by i+64 <= len(src)
	v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
	//nolint:gosec // bounded by i+64 <= len(src)
	v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i+32)))
	vLBR := archsimd.LoadInt8x32Array(&vecLBrack)
	vRBR := archsimd.LoadInt8x32Array(&vecRBrack)
	lbr := uint64(v0.Equal(vLBR).ToBits()) | (uint64(v1.Equal(vLBR).ToBits()) << 32)
	rbr := uint64(v0.Equal(vRBR).ToBits()) | (uint64(v1.Equal(vRBR).ToBits()) << 32)
	for br := lbr | rbr; br != 0; {
		tz := bits.TrailingZeros64(br)
		br &= br - 1
		if (lbr>>uint(tz))&1 != 0 {
			relDepth++
			if relDepth > maxRel {
				maxRel = relDepth
			}
			if relDepth > availDepth {
				return 0, 0, false
			}
		} else {
			relDepth--
			if relDepth < 0 {
				return 0, 0, false
			}
		}
	}
	return relDepth, maxRel, true
}

//go:noinline
func scanNumberArrayRareBlock(src []byte, i int, carry uint64, relDepth, baseDepth, maxDepth int) (uint64, int, int, bool) {
	//nolint:gosec // read-only base pointer bounded by caller i+64 <= len(src)
	base := unsafe.Pointer(unsafe.SliceData(src))
	//nolint:gosec // bounded by i+64 <= len(src)
	v0 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i)))
	//nolint:gosec // bounded by i+64 <= len(src)
	v1 := archsimd.LoadInt8x32Array((*[32]int8)(unsafe.Add(base, i+32)))
	v0F := archsimd.LoadInt8x32Array(&vec0F)
	vZero := v0F.Xor(v0F)
	hi0 := v0.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)
	hi1 := v1.AsUint16x16().ShiftAllRight(4).AsInt8x32().And(v0F)

	vNumHi := archsimd.LoadUint8x32Array(&vecNumHi).AsInt8x32()
	vNumLo := archsimd.LoadUint8x32Array(&vecNumLo).AsInt8x32()
	cls0 := vNumLo.PermuteOrZeroGrouped(v0).And(vNumHi.PermuteOrZeroGrouped(hi0))
	cls1 := vNumLo.PermuteOrZeroGrouped(v1).And(vNumHi.PermuteOrZeroGrouped(hi1))
	zeroMask := uint64(cls0.Equal(vZero).ToBits()) | (uint64(cls1.Equal(vZero).ToBits()) << 32)

	vRareHi := archsimd.LoadUint8x32Array(&vecRareHi).AsInt8x32()
	vRareLo := archsimd.LoadUint8x32Array(&vecRareLo).AsInt8x32()
	v03 := archsimd.LoadUint8x32Array(&vec03).AsInt8x32()
	rc0 := vRareLo.PermuteOrZeroGrouped(v0).And(vRareHi.PermuteOrZeroGrouped(hi0))
	rc1 := vRareLo.PermuteOrZeroGrouped(v1).And(vRareHi.PermuteOrZeroGrouped(hi1))
	invMask := zeroMask & (uint64(rc0.Equal(vZero).ToBits()) | (uint64(rc1.Equal(vZero).ToBits()) << 32))
	if invMask != 0 {
		return 0, 0, 0, false
	}

	rbr := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(1).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(1).AsInt8x32()).ToBits()) << 32)
	lbr := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(2).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(2).AsInt8x32()).ToBits()) << 32)
	comma := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(3).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(3).AsInt8x32()).ToBits()) << 32)
	minus := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) << 32)
	dot := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) << 32)
	zero := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(6).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(6).AsInt8x32()).ToBits()) << 32)
	dig19 := uint64(vZero.Greater(cls0.AsUint16x16().ShiftAllLeft(7).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(cls1.AsUint16x16().ShiftAllLeft(7).AsInt8x32()).ToBits()) << 32)
	digit := dig19 | zero

	ws := uint64(^rc0.And(v03).Equal(vZero).ToBits()) | (uint64(^rc1.And(v03).Equal(vZero).ToBits()) << 32)
	plus := uint64(vZero.Greater(rc0.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(rc1.AsUint16x16().ShiftAllLeft(5).AsInt8x32()).ToBits()) << 32)
	exp := uint64(vZero.Greater(rc0.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) |
		(uint64(vZero.Greater(rc1.AsUint16x16().ShiftAllLeft(4).AsInt8x32()).ToBits()) << 32)

	num := digit | dot | exp | minus | plus
	prevNumFull := (num << 1) | ((carry >> 3) & 1)

	sumLBR, cLBR := bits.Add64(ws, lbr<<1, carry&1)
	afterLBR := sumLBR ^ ws
	nextCarryLBR := cLBR | (lbr >> 63)

	sumComma, cComma := bits.Add64(ws, comma<<1, (carry>>1)&1)
	afterComma := sumComma ^ ws
	nextCarryComma := cComma | (comma >> 63)

	valueEnd := (rbr << 1) | (prevNumFull &^ num)
	sumVal, cVal := bits.Add64(ws, valueEnd, (carry>>2)&1)
	afterValue := sumVal ^ ws
	nextCV := cVal | (rbr >> 63)

	numStart := afterLBR | afterComma
	prevNeedDig := (carry >> 6) & 1
	prevNeedDigSgn := (carry >> 7) & 1
	needDigitErr := (prevNeedDig | ((minus | plus | dot) << 1)) &^ digit
	needDigitOrSignErr := (prevNeedDigSgn | (exp << 1)) &^ (digit | minus | plus)
	prevExpFull := (exp << 1) | prevNeedDigSgn
	minusErr := minus &^ (numStart | prevExpFull)
	plusErr := plus &^ prevExpFull
	prevDigit := (digit << 1) | (((carry >> 3) & 1) &^ (prevNeedDig | prevNeedDigSgn))
	dotErr := dot &^ prevDigit
	expErr := exp &^ prevDigit
	leadZero := zero & (numStart | ((minus & numStart) << 1) | ((carry >> 9) & 1))
	leadZeroErr := ((leadZero << 1) | ((carry >> 8) & 1)) & digit

	sumDot, nextDot := bits.Add64(num, dot, (carry>>4)&1)
	dotRepeatErr := sumDot & dot
	sumExp, nextExp := bits.Add64(num, exp, (carry>>5)&1)
	expRepeatOrDotAfterErr := (sumExp & exp) | (^sumExp & dot)
	sepErr := (afterLBR & comma) | (afterComma & (comma | rbr)) | (afterValue & (lbr | num))

	if (needDigitErr | needDigitOrSignErr | minusErr | plusErr | dotErr | expErr | leadZeroErr | dotRepeatErr | expRepeatOrDotAfterErr | sepErr) != 0 {
		return 0, 0, 0, false
	}

	nOpen := popcnt64(lbr)
	nClose := popcnt64(rbr)
	if baseDepth+relDepth+nOpen > maxDepth {
		return 0, 0, 0, false
	}
	blockMax := 0
	if nClose <= relDepth {
		blockMax = relDepth + nOpen
		relDepth += nOpen - nClose
	} else {
		tmpDepth := relDepth
		for br := lbr | rbr; br != 0; {
			tz := bits.TrailingZeros64(br)
			br &= br - 1
			if (lbr>>uint(tz))&1 != 0 {
				tmpDepth++
				if tmpDepth > blockMax {
					blockMax = tmpDepth
				}
				if baseDepth+tmpDepth > maxDepth {
					return 0, 0, 0, false
				}
			} else {
				tmpDepth--
				if tmpDepth < 0 {
					return 0, 0, 0, false
				}
			}
		}
		relDepth = tmpDepth
	}

	nextCarry := nextCarryLBR |
		(nextCarryComma << 1) |
		(nextCV << 2) |
		((num >> 63) << 3) |
		(nextDot << 4) |
		(nextExp << 5) |
		(((minus | plus | dot) >> 63) << 6) |
		((exp >> 63) << 7) |
		((leadZero >> 63) << 8) |
		(((minus & numStart) >> 63) << 9)
	return nextCarry, relDepth, blockMax, true
}

//go:noinline
func scanNumberArrayTail(src []byte, i, baseDepth, relDepth, maxRel, maxDepth int, carry uint64, allowTrunc bool) (int, int, int, numArrayStatus) {
	n := len(src)
	depth := baseDepth + relDepth
	maxArrDepth := baseDepth + maxRel
	if depth > maxArrDepth {
		maxArrDepth = depth
	}

	prevCarryLBR := carry & 1
	prevCarryComma := (carry >> 1) & 1
	prevNum := (carry >> 3) & 1
	prevDot := (carry >> 4) & 1
	prevExp := (carry >> 5) & 1
	prevNeedDigit := (carry >> 6) & 1
	prevNeedDigitOrSign := (carry >> 7) & 1
	prevLeadZero := (carry >> 8) & 1
	prevStartMinus := (carry >> 9) & 1

	var state uint8
	if prevNum != 0 {
		if prevStartMinus != 0 {
			if i >= n {
				if allowTrunc {
					return i, depth, maxArrDepth, numArrTruncatedZero
				}
				return i, depth, maxArrDepth, numArrInvalid
			}
			if src[i] == '0' {
				i++
				if i < n && src[i]-'0' <= 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
			} else if src[i]-'1' <= 8 {
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			} else {
				return i, depth, maxArrDepth, numArrInvalid
			}
			if i < n && src[i] == '.' {
				i++
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
			if i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
		} else if prevNeedDigit != 0 {
			if i >= n {
				if allowTrunc {
					return i, depth, maxArrDepth, numArrTruncatedZero
				}
				return i, depth, maxArrDepth, numArrInvalid
			}
			if src[i]-'0' > 9 {
				return i, depth, maxArrDepth, numArrInvalid
			}
			i++
			for i < n && src[i]-'0' <= 9 {
				i++
			}
			if prevDot == 0 && prevExp == 0 && i < n && src[i] == '.' {
				i++
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
			if prevExp == 0 && i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
		} else if prevNeedDigitOrSign != 0 {
			if i < n && (src[i] == '+' || src[i] == '-') {
				i++
			}
			if i >= n {
				if allowTrunc {
					return i, depth, maxArrDepth, numArrTruncatedZero
				}
				return i, depth, maxArrDepth, numArrInvalid
			}
			if src[i]-'0' > 9 {
				return i, depth, maxArrDepth, numArrInvalid
			}
			i++
			for i < n && src[i]-'0' <= 9 {
				i++
			}
		} else {
			if prevLeadZero != 0 && i < n && src[i]-'0' <= 9 {
				return i, depth, maxArrDepth, numArrInvalid
			}
			if prevLeadZero == 0 {
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
			if prevDot == 0 && prevExp == 0 && i < n && src[i] == '.' {
				i++
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
			if prevExp == 0 && i < n && (src[i]|0x20) == 'e' {
				i++
				if i < n && (src[i] == '+' || src[i] == '-') {
					i++
				}
				if i >= n {
					if allowTrunc {
						return i, depth, maxArrDepth, numArrTruncatedZero
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i]-'0' > 9 {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				for i < n && src[i]-'0' <= 9 {
					i++
				}
			}
		}
		state = numTailAfterValue
	} else if prevCarryLBR != 0 {
		state = numTailAfterLBR
	} else if prevCarryComma != 0 {
		state = numTailAfterComma
	} else {
		state = numTailAfterValue
	}

	wsStart := i
	for wsStart > 0 && charFlags[src[wsStart-1]]&flagWhitespace != 0 {
		wsStart--
	}

	for {
		if state != numTailAfterValue {
			if i < n && (i <= wsStart || charFlags[src[i-1]]&flagWhitespace == 0) {
				wsStart = i
			}
			i = skipWS(src, i)
			if i >= n {
				if !allowTrunc {
					return i, depth, maxArrDepth, numArrInvalid
				}
				if state == numTailAfterComma {
					commaPos := wsStart - 1
					for commaPos > 0 && src[commaPos] != ',' {
						commaPos--
					}
					if commaPos > 0 && charFlags[src[commaPos-1]]&flagWhitespace != 0 {
						return i, depth, maxArrDepth, numArrInvalid
					}
					return commaPos, depth, maxArrDepth, numArrTruncatedComma
				}
				return wsStart, depth, maxArrDepth, numArrTruncatedWS
			}
			b := src[i]
			if b == '[' {
				if depth >= maxDepth {
					return i, depth, maxArrDepth, numArrInvalid
				}
				depth++
				if depth > maxArrDepth {
					maxArrDepth = depth
				}
				wsStart = i + 1
				i = skipWS(src, wsStart)
				if i >= n {
					if allowTrunc {
						return wsStart, depth, maxArrDepth, numArrTruncatedWS
					}
					return i, depth, maxArrDepth, numArrInvalid
				}
				if src[i] == ']' {
					i++
					depth--
					wsStart = i
					state = numTailAfterValue
					continue
				}
				state = numTailAfterLBR
				continue
			}
			if b == ']' {
				if state == numTailAfterComma {
					return i, depth, maxArrDepth, numArrInvalid
				}
				i++
				depth--
				if depth < baseDepth {
					return i, depth, maxArrDepth, numArrClosed
				}
				wsStart = i
				state = numTailAfterValue
				continue
			}
			if b == '-' || b-'0' <= 9 {
				numStart := i
				if b == '-' {
					i++
					if i >= n {
						if allowTrunc {
							return i, depth, maxArrDepth, numArrTruncatedZero
						}
						return numStart, depth, maxArrDepth, numArrInvalid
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
					return numStart, depth, maxArrDepth, numArrInvalid
				}
				if i < n && src[i] == '.' {
					i++
					if i >= n {
						if allowTrunc {
							return i, depth, maxArrDepth, numArrTruncatedZero
						}
						return numStart, depth, maxArrDepth, numArrInvalid
					}
					if src[i]-'0' > 9 {
						return numStart, depth, maxArrDepth, numArrInvalid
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
						if allowTrunc {
							return i, depth, maxArrDepth, numArrTruncatedZero
						}
						return numStart, depth, maxArrDepth, numArrInvalid
					}
					if src[i]-'0' > 9 {
						return numStart, depth, maxArrDepth, numArrInvalid
					}
					i++
					for i < n && src[i]-'0' <= 9 {
						i++
					}
				}
				wsStart = i
				state = numTailAfterValue
				continue
			}
			return i, depth, maxArrDepth, numArrNeedValue
		}

		wsStart = i
		for wsStart > 0 && charFlags[src[wsStart-1]]&flagWhitespace != 0 {
			wsStart--
		}
		i = skipWS(src, i)
		if i >= n {
			if allowTrunc {
				return wsStart, depth, maxArrDepth, numArrTruncatedWS
			}
			return i, depth, maxArrDepth, numArrInvalid
		}
		if src[i] == ']' {
			i++
			depth--
			if depth < baseDepth {
				return i, depth, maxArrDepth, numArrClosed
			}
			wsStart = i
			continue
		}
		if src[i] != ',' {
			return i, depth, maxArrDepth, numArrInvalid
		}
		commaPos := i
		i = skipWS(src, i+1)
		if i >= n {
			if !allowTrunc || wsStart != commaPos {
				return i, depth, maxArrDepth, numArrInvalid
			}
			return commaPos, depth, maxArrDepth, numArrTruncatedComma
		}
		wsStart = commaPos + 1
		state = numTailAfterComma
	}
}
