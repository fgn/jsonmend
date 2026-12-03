package jsonmend

const (
	flagWhitespace uint8 = 1 << iota
	flagWsNoNewline
	flagDigit
	flagHex
	flagDelimiter
	flagUnquotedDelimiter
	flagStartOfValue
	flagFuncNameStart
)

const (
	flagFuncName uint8 = 1 << iota
	flagURLChar
	flagValidEscape
	flagRegexFlag
	flagASCIIQuote
	flagSafeDoubleStr
	flagSafeSingleStr
	flagSafeSingleLikeStr
)

type quoteMode uint8

const (
	quoteDouble quoteMode = iota
	quoteSingle
	quoteSingleLike
	quoteDoubleLike
)

var (
	charFlags       [256]uint8
	extraFlags      [256]uint8
	scanHint        [256]uint8
	unquotedKeySafe [256]uint8
)

const (
	hintDot         uint8 = 1
	hintWsOrComment uint8 = 2
)

const hexDigits = "0123456789abcdef"

func init() {
	for _, b := range []byte{' ', '\t', '\r', '\n'} {
		charFlags[b] |= flagWhitespace
		scanHint[b] |= hintWsOrComment
	}
	scanHint['/'] |= hintWsOrComment
	scanHint['.'] |= hintDot
	for b := 0x80; b < 256; b++ {
		scanHint[b] |= hintWsOrComment
	}
	for _, b := range []byte{' ', '\t', '\r'} {
		charFlags[b] |= flagWsNoNewline
	}
	for b := byte('0'); b <= '9'; b++ {
		charFlags[b] |= flagDigit | flagHex | flagStartOfValue
		extraFlags[b] |= flagFuncName | flagURLChar
	}
	for b := byte('a'); b <= 'f'; b++ {
		charFlags[b] |= flagHex
	}
	for b := byte('A'); b <= 'F'; b++ {
		charFlags[b] |= flagHex
	}
	for b := byte('a'); b <= 'z'; b++ {
		charFlags[b] |= flagStartOfValue | flagFuncNameStart
		extraFlags[b] |= flagFuncName | flagURLChar
	}
	for b := byte('A'); b <= 'Z'; b++ {
		charFlags[b] |= flagStartOfValue | flagFuncNameStart
		extraFlags[b] |= flagFuncName | flagURLChar
	}
	for _, b := range []byte{',', ':', '[', ']', '/', '{', '}', '(', ')', '\n', '+'} {
		charFlags[b] |= flagDelimiter
	}
	for _, b := range []byte{',', '[', ']', '/', '{', '}', '\n', '+'} {
		charFlags[b] |= flagUnquotedDelimiter
	}
	for _, b := range []byte{'{', '[', '_', '-', '"', '\'', '`'} {
		charFlags[b] |= flagStartOfValue
	}
	for _, b := range []byte{'_', '$'} {
		charFlags[b] |= flagFuncNameStart
		extraFlags[b] |= flagFuncName
	}
	for _, b := range []byte{'-', '.', '_', '~', ':', '/', '?', '#', '@', '!', '$', '&', '\'', '(', ')', '*', '+', ';', '=', '%'} {
		extraFlags[b] |= flagURLChar
	}
	for _, b := range []byte{'"', '\\', '/', 'b', 'f', 'n', 'r', 't'} {
		extraFlags[b] |= flagValidEscape
	}
	for _, b := range []byte{'d', 'g', 'i', 'm', 's', 'u', 'v', 'y'} {
		extraFlags[b] |= flagRegexFlag
	}
	for _, b := range []byte{'"', '\'', '`'} {
		extraFlags[b] |= flagASCIIQuote
	}
	for b := byte(0x20); b < 0x80; b++ {
		if b != '"' && b != '\\' {
			extraFlags[b] |= flagSafeDoubleStr
			if b != '\'' {
				extraFlags[b] |= flagSafeSingleStr
				if b != '`' {
					extraFlags[b] |= flagSafeSingleLikeStr
				}
			}
		}
	}
	for b := byte(0x21); b < 0x80; b++ {
		if b != ':' && b != '"' && b != '\\' &&
			charFlags[b]&flagUnquotedDelimiter == 0 &&
			extraFlags[b]&flagASCIIQuote == 0 {
			unquotedKeySafe[b] = 1
		}
	}
}

func isWhitespaceByte(b byte) bool {
	return charFlags[b]&flagWhitespace != 0
}

func isWsNoNewlineByte(b byte) bool {
	return charFlags[b]&flagWsNoNewline != 0
}

func isDigitByte(b byte) bool {
	return charFlags[b]&flagDigit != 0
}

func isHexByte(b byte) bool {
	return charFlags[b]&flagHex != 0
}

func isDelimiterByte(b byte) bool {
	return charFlags[b]&flagDelimiter != 0
}

func isUnquotedDelimiterByte(b byte) bool {
	return charFlags[b]&flagUnquotedDelimiter != 0
}

func isFuncNameStartByte(b byte) bool {
	return charFlags[b]&flagFuncNameStart != 0
}

func isFuncNameByte(b byte) bool {
	return extraFlags[b]&flagFuncName != 0
}

func isURLCharByte(b byte) bool {
	return extraFlags[b]&flagURLChar != 0
}

func isValidEscapeByte(b byte) bool {
	return extraFlags[b]&flagValidEscape != 0
}

func isRegexFlagByte(b byte) bool {
	return extraFlags[b]&flagRegexFlag != 0
}

func specialWhitespaceSize(src []byte, i int) int {
	b := src[i]
	if b < 0x80 {
		return 0
	}
	n := len(src)
	switch b {
	case 0xC2:
		if i+1 < n && src[i+1] == 0xA0 {
			return 2
		}
	case 0xE1:
		if i+2 < n && src[i+1] == 0xA0 && src[i+2] == 0x8E {
			return 3
		}
	case 0xE2:
		if i+2 < n {
			b1, b2 := src[i+1], src[i+2]
			if b1 == 0x80 && ((b2 >= 0x80 && b2 <= 0x8B) || b2 == 0xAF) {
				return 3
			}
			if b1 == 0x81 && b2 == 0x9F {
				return 3
			}
		}
	case 0xE3:
		if i+2 < n && src[i+1] == 0x80 && src[i+2] == 0x80 {
			return 3
		}
	case 0xEF:
		if i+2 < n && src[i+1] == 0xBB && src[i+2] == 0xBF {
			return 3
		}
	}
	return 0
}

func decodeQuoteAt(src []byte, i int) (quoteMode, int) {
	b := src[i]
	if b == '"' {
		return quoteDouble, 1
	}
	if b == '\'' {
		return quoteSingle, 1
	}
	if b == '`' {
		return quoteSingleLike, 1
	}
	if b < 0x80 {
		return 0, 0
	}
	return decodeUTF8QuoteAt(src, i)
}

func decodeUTF8QuoteAt(src []byte, i int) (quoteMode, int) {
	switch src[i] {
	case 0xC2:
		if i+1 < len(src) && src[i+1] == 0xB4 {
			return quoteSingleLike, 2
		}
	case 0xE2:
		if i+2 < len(src) && src[i+1] == 0x80 {
			switch src[i+2] {
			case 0x98, 0x99:
				return quoteSingleLike, 3
			case 0x9C, 0x9D:
				return quoteDoubleLike, 3
			}
		}
	}
	return 0, 0
}

func isQuoteAt(src []byte, i int) bool {
	b := src[i]
	if b < 0x80 {
		return extraFlags[b]&flagASCIIQuote != 0
	}
	_, sz := decodeUTF8QuoteAt(src, i)
	return sz > 0
}

func endQuoteSize(mode quoteMode, src []byte, i int) int {
	b := src[i]
	if mode == quoteDouble {
		if b == '"' {
			return 1
		}
		return 0
	}
	if mode == quoteSingle {
		if b == '\'' {
			return 1
		}
		return 0
	}
	return endQuoteSizeSpecial(mode, src, i)
}

func endQuoteSizeSpecial(mode quoteMode, src []byte, i int) int {
	b := src[i]
	if b < 0x80 {
		if mode == quoteSingleLike {
			if b == '\'' || b == '`' {
				return 1
			}
			return 0
		}
		if b == '"' {
			return 1
		}
		return 0
	}
	m, sz := decodeUTF8QuoteAt(src, i)
	if sz > 0 && m == mode {
		return sz
	}
	return 0
}

func isStartOfValueAt(src []byte, i int) bool {
	b := src[i]
	if b < 0x80 {
		return charFlags[b]&flagStartOfValue != 0
	}
	_, sz := decodeUTF8QuoteAt(src, i)
	return sz > 0
}

func hasURLPrefix(src []byte) bool {
	if len(src) < 6 {
		return false
	}
	switch src[0] | 0x20 {
	case 'h':
		return hasPrefixFold(src, "http://") || hasPrefixFold(src, "https://")
	case 'f':
		return hasPrefixFold(src, "ftp://") || hasPrefixFold(src, "file://")
	case 'm':
		return hasPrefixFold(src, "mailto://")
	case 'd':
		return hasPrefixFold(src, "data://")
	case 'i':
		return hasPrefixFold(src, "irc://")
	}
	return false
}

func hasPrefixFold(src []byte, lowerPrefix string) bool {
	if len(src) < len(lowerPrefix) {
		return false
	}
	for i := range len(lowerPrefix) {
		c := src[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}
