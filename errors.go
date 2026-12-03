package jsonmend

import (
	"errors"
	"fmt"
)

var (
	// ErrUnexpectedEnd reports that input ended before a JSON value was complete.
	ErrUnexpectedEnd = errors.New("unexpected end of json string")
	// ErrObjectKeyExpected reports that an object key could not be parsed.
	ErrObjectKeyExpected = errors.New("object key expected")
	// ErrColonExpected reports that an object key is not followed by a colon.
	ErrColonExpected = errors.New("colon expected")
	// ErrInvalidCharacter reports an invalid character inside a JSON string.
	ErrInvalidCharacter = errors.New("invalid character")
	// ErrUnexpectedCharacter reports a character that cannot be repaired in context.
	ErrUnexpectedCharacter = errors.New("unexpected character")
	// ErrInvalidUnicode reports an invalid Unicode escape sequence.
	ErrInvalidUnicode = errors.New("invalid unicode character")
	// ErrMaxDepthExceeded reports that nesting exceeds the configured depth limit.
	ErrMaxDepthExceeded = errors.New("maximum nesting depth exceeded")
)

// Error reports a non-repairable parse failure and its 0-based byte offset in the input.
type Error struct {
	Message  string
	Position int
	Err      error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s at position %d: %v", e.Message, e.Position, e.Err)
	}
	return fmt.Sprintf("%s at position %d", e.Message, e.Position)
}

func (e *Error) Unwrap() error {
	return e.Err
}

func sentinelError(err error, position int) *Error {
	return &Error{Message: err.Error(), Position: position, Err: err}
}

func invalidControlCharError(b byte, position int) *Error {
	return &Error{
		Message:  fmt.Sprintf("invalid character \"\\\\u%04x\"", b),
		Position: position,
		Err:      ErrInvalidCharacter,
	}
}
