package jsonmend

// DefaultMaxDepth is the default maximum nesting depth for objects, arrays, and function wrappers.
const DefaultMaxDepth = 10000

// Options configures JSON repair behavior. The zero value uses safe defaults.
type Options struct {
	// MaxDepth bounds nested containers (objects, arrays, function wrappers).
	// Values <= 0 use DefaultMaxDepth.
	MaxDepth int

	// ExtractJSON locates and repairs the first JSON value or fenced code block
	// embedded inside surrounding non-JSON text (such as LLM prose).
	ExtractJSON bool

	// EscapeControlChars escapes raw control characters in U+0000..U+001F
	// (other than \b, \f, \n, \r, \t which are always escaped) as \u00xx
	// instead of returning ErrInvalidCharacter.
	EscapeControlChars bool
}

func (o Options) maxDepth() int {
	if o.MaxDepth <= 0 {
		return DefaultMaxDepth
	}
	return o.MaxDepth
}

// Repair repairs malformed JSON-like text into valid RFC 8259 JSON using default options.
// If text is already valid RFC 8259 JSON, Repair returns text unchanged without allocating.
func Repair(text string) (string, error) {
	return (Options{}).Repair(text)
}

// RepairBytes repairs malformed JSON-like bytes into valid RFC 8259 JSON using default options.
// The returned slice never aliases src.
func RepairBytes(src []byte) ([]byte, error) {
	return (Options{}).RepairBytes(src)
}

// AppendRepair appends repaired RFC 8259 JSON for src to dst using default options
// and returns the extended slice.
func AppendRepair(dst, src []byte) ([]byte, error) {
	return (Options{}).AppendRepair(dst, src)
}
