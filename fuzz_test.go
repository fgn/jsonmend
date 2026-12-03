package jsonmend_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"unicode/utf8"

	"github.com/fgn/jsonmend"
)

var commonFuzzSeeds = [][]byte{
	[]byte(``),
	[]byte(`   `),
	[]byte(`{}`),
	[]byte(`[]`),
	[]byte(`null`),
	[]byte(`true`),
	[]byte(`false`),
	[]byte(`0`),
	[]byte(`-0`),
	[]byte(`123.456e-7`),
	[]byte(`"hello\nworld\t\"\\\/\b\f\r\u0041"`),
	[]byte(`["hello,"]`),
	[]byte(`{"a":2.3e100,"b":"str","c":null,"d":false,"e":[1,2,3]}`),
	[]byte(`{'a':'b','c':"d"}`),
	[]byte("{“a”:“b”, ‘c’:‘d’, `e´:`f´}"),
	[]byte(`{a: 1, b: True, c: False, d: None, e: undefined}`),
	[]byte(`/* comment */ {a: 1, // line comment` + "\n" + `b: [1, 2, ...],}`),
	[]byte(`"The TV has a 24" screen"`),
	[]byte(`\"escaped \\"inner\\"\"`),
	[]byte(`"hello" + /* c */ " world"`),
	[]byte(`callback_123({"a": NumberLong(2), "id": ObjectId("123")});`),
	[]byte(`{regex: /foo"; console.log(-1); "/gi}`),
	[]byte("```json\n{\"a\": 1, \"b\": \"10 mg/dag\\n- recent\\n- public/a.txt\"}\n```"),
	[]byte("[```\n{\"a\": 1}\n```]"),
	[]byte("{\"a\":1}\n{\"b\":2}\n"),
	[]byte("1,2,3,"),
	[]byte(`{"url": https://example.com/a?b=1, "uuid": 746de9ad-d4ff-4c66-97d7-00a92ad46967}`),
	[]byte(`{"a": 2., "b": 2e+, "c": -, "d": 0789}`),
	[]byte(`{"foo": "bar\u20`),
	[]byte(`{"foo": "bar\`),
	[]byte(`"\uZ000"`),
	[]byte("\"abc\x00\x1fdef\""),
	[]byte("\"raw\nnewline\ttab\""),
	[]byte(`{"Configuration": "10 req/s\n- 2x/req\n- recent deploy\n- history/public.txt`),
	[]byte(`{a: foo\bar, b: say "hi"}`),
	[]byte(`"\xff\xfe"`),
	[]byte("\"\xff\xc3(\""),
	[]byte(`[[[[[[[[[[0]]]]]]]]]]`),
	[]byte(`{:2}`),
	[]byte(`{"a",`),
	[]byte(`{"a":2}{}`),
	[]byte(`{"a":2}}]} `),
	[]byte(`[{"i":1{"i":2}]`),
	[]byte(`"foo\,"x`),
	[]byte(`{"a":"b,c,"d":"e"}`),
	[]byte(`{ "height": "(5'3")" }`),
	[]byte(`"The TV is 72""`),
	[]byte(`"the list [1, 2"] more"`),
	[]byte(`{a: "{"}`),
	[]byte(`[.3, -.3, ., 00., 05e, .2e-3]`),
	[]byte(`{&quot;a&quot;: &quot;b &amp; &#92; &#x22;&quot;}`),
}

func FuzzRepair(f *testing.F) {
	for _, seed := range commonFuzzSeeds {
		f.Add(seed)
	}

	escOpts := jsonmend.Options{EscapeControlChars: true}
	depthOpts := jsonmend.Options{MaxDepth: 8}

	f.Fuzz(func(t *testing.T, src []byte) {
		strSrc := string(src)
		out, err := jsonmend.Repair(strSrc)
		outBytes, errBytes := jsonmend.RepairBytes(src)

		if (err == nil) != (errBytes == nil) {
			t.Fatalf("Repair vs RepairBytes error mismatch for %q: Repair err=%v, RepairBytes err=%v", src, err, errBytes)
		}

		if err == nil {
			if string(outBytes) != out {
				t.Fatalf("Repair vs RepairBytes output mismatch for %q:\nRepair:      %q\nRepairBytes: %q", src, out, string(outBytes))
			}
			if !json.Valid([]byte(out)) {
				t.Fatalf("Repair(%q) returned nil error with invalid JSON: %q", src, out)
			}
			if !utf8.ValidString(out) {
				t.Fatalf("Repair(%q) returned invalid UTF-8: %q", src, out)
			}
			if !jsonmend.Valid([]byte(out)) {
				t.Fatalf("Repair(%q) output rejected by jsonmend.Valid: %q", src, out)
			}
			out2, err2 := jsonmend.Repair(out)
			if err2 != nil || out2 != out {
				t.Fatalf("Repair not idempotent for %q: out=%q, Repair(out)=(%q, %v)", src, out, out2, err2)
			}
		} else {
			if out != "" {
				t.Fatalf("Repair(%q) returned non-empty output %q on error %v", src, out, err)
			}
			if len(outBytes) != 0 {
				t.Fatalf("RepairBytes(%q) returned non-empty output %q on error %v", src, outBytes, errBytes)
			}
			var repairErr *jsonmend.Error
			if !errors.As(err, &repairErr) {
				t.Fatalf("Repair(%q) returned non-*jsonmend.Error: %T (%v)", src, err, err)
			}
			if repairErr.Position < 0 || repairErr.Position > len(src) {
				t.Fatalf("Repair(%q) returned out-of-bounds Position %d (len=%d)", src, repairErr.Position, len(src))
			}
			if repairErr.Unwrap() == nil {
				t.Fatalf("Repair(%q) returned *jsonmend.Error with nil wrapped sentinel: %v", src, repairErr)
			}
		}

		if jsonmend.Valid(src) {
			if !json.Valid(src) {
				t.Fatalf("Valid(%q) = true, but encoding/json.Valid = false", src)
			}
			if err != nil || out != strSrc {
				t.Fatalf("Valid(%q) = true, but Repair returned (%q, %v)", src, out, err)
			}
		}

		if escOut, escErr := escOpts.Repair(strSrc); escErr == nil {
			if !json.Valid([]byte(escOut)) {
				t.Fatalf("EscapeControlChars.Repair(%q) returned invalid JSON: %q", src, escOut)
			}
		}

		if depthOut, depthErr := depthOpts.Repair(strSrc); depthErr == nil {
			if !json.Valid([]byte(depthOut)) {
				t.Fatalf("MaxDepth(8).Repair(%q) returned invalid JSON: %q", src, depthOut)
			}
			if !depthOpts.Valid([]byte(depthOut)) {
				t.Fatalf("MaxDepth(8).Repair(%q) output exceeded MaxDepth(8): %q", src, depthOut)
			}
			if depthOut2, depthErr2 := depthOpts.Repair(depthOut); depthErr2 != nil || depthOut2 != depthOut {
				t.Fatalf("MaxDepth(8).Repair not idempotent for %q: out=%q, second=(%q, %v)", src, depthOut, depthOut2, depthErr2)
			}
		}
	})
}

func FuzzAppendRepair(f *testing.F) {
	prefixes := [][]byte{
		[]byte(``),
		[]byte(`PREFIX:`),
		[]byte("  , \n"),
		[]byte(`{"prior":[1,2],`),
		[]byte(`"`),
	}
	for i, seed := range commonFuzzSeeds {
		f.Add(prefixes[i%len(prefixes)], seed)
	}

	f.Fuzz(func(t *testing.T, prefix, src []byte) {
		wantStr, wantErr := jsonmend.Repair(string(src))

		for _, extraCap := range []int{0, len(src)*2 + 64} {
			dst := make([]byte, len(prefix), len(prefix)+extraCap)
			copy(dst, prefix)

			out, err := jsonmend.AppendRepair(dst, src)

			if !bytes.Equal(dst[:len(prefix)], prefix) {
				t.Fatalf("AppendRepair mutated caller prefix backing bytes for prefix=%q src=%q: got %q", prefix, src, dst[:len(prefix)])
			}
			if (err == nil) != (wantErr == nil) {
				t.Fatalf("AppendRepair vs Repair error mismatch for prefix=%q src=%q: AppendRepair err=%v, Repair err=%v", prefix, src, err, wantErr)
			}
			if len(out) >= len(prefix) && !bytes.HasPrefix(out, prefix) {
				t.Fatalf("AppendRepair altered returned prefix for prefix=%q src=%q: got %q", prefix, src, out[:len(prefix)])
			}
			if err == nil {
				if len(out) < len(prefix) {
					t.Fatalf("AppendRepair truncated output below prefix length for prefix=%q src=%q", prefix, src)
				}
				tail := out[len(prefix):]
				if string(tail) != wantStr {
					t.Fatalf("AppendRepair tail != Repair for prefix=%q src=%q:\nAppendRepair: %q\nRepair:       %q", prefix, src, string(tail), wantStr)
				}
				if !json.Valid(tail) {
					t.Fatalf("AppendRepair(%q, %q) produced invalid JSON tail: %q", prefix, src, tail)
				}
			}
		}
	})
}

func FuzzExtractJSON(f *testing.F) {
	extractSeeds := [][]byte{
		[]byte(`Here is the JSON: {"a": 1, "b": "ok"} Thanks!`),
		[]byte("Sure!\n```json\n{\"a\": 1, \"b\": \"line1\\nline2\"}\n```\nDone."),
		[]byte("Note: [1, 2, 3,] followed by text."),
		[]byte("Start ```\n{k: 'v', flag: True}\n``` end"),
		[]byte("Truncated response:\n{\"section\": \"10 mg/dag\\n- recent"),
		[]byte("No JSON here at all, just plain text."),
		[]byte("Braces in prose { not json? } and then {\"real\": 1}"),
		[]byte(`{"already":"valid"}`),
		[]byte("```json\n"),
		[]byte("prefix\x00{\"a\":\"\x1f\"}"),
	}
	for _, seed := range extractSeeds {
		f.Add(seed)
	}
	for _, seed := range commonFuzzSeeds {
		f.Add(seed)
	}

	opts := jsonmend.Options{ExtractJSON: true}
	escOpts := jsonmend.Options{ExtractJSON: true, EscapeControlChars: true}

	f.Fuzz(func(t *testing.T, src []byte) {
		strSrc := string(src)
		out, err := opts.Repair(strSrc)
		outBytes, errBytes := opts.RepairBytes(src)

		if (err == nil) != (errBytes == nil) {
			t.Fatalf("ExtractJSON Repair vs RepairBytes error mismatch for %q: %v vs %v", src, err, errBytes)
		}

		if err == nil {
			if string(outBytes) != out {
				t.Fatalf("ExtractJSON Repair vs RepairBytes output mismatch for %q", src)
			}
			if !json.Valid([]byte(out)) {
				t.Fatalf("ExtractJSON.Repair(%q) returned invalid JSON: %q", src, out)
			}
			if !utf8.ValidString(out) {
				t.Fatalf("ExtractJSON.Repair(%q) returned invalid UTF-8: %q", src, out)
			}
			if !jsonmend.Valid([]byte(out)) {
				t.Fatalf("ExtractJSON.Repair(%q) output rejected by jsonmend.Valid: %q", src, out)
			}
			out2, err2 := opts.Repair(out)
			if err2 != nil || out2 != out {
				t.Fatalf("ExtractJSON.Repair not idempotent for %q: out=%q, second=(%q, %v)", src, out, out2, err2)
			}
		}

		if jsonmend.Valid(src) {
			if err != nil || out != strSrc {
				t.Fatalf("Valid(%q) = true, but ExtractJSON.Repair returned (%q, %v)", src, out, err)
			}
		}

		if escOut, escErr := escOpts.Repair(strSrc); escErr == nil {
			if !json.Valid([]byte(escOut)) {
				t.Fatalf("ExtractJSON+EscapeControlChars.Repair(%q) returned invalid JSON: %q", src, escOut)
			}
		}
	})
}

func FuzzValid(f *testing.F) {
	for _, seed := range commonFuzzSeeds {
		f.Add(seed)
	}
	extraValidSeeds := [][]byte{
		[]byte(`01`),
		[]byte(`-01`),
		[]byte(`+1`),
		[]byte(`.5`),
		[]byte(`1.`),
		[]byte(`1e`),
		[]byte(`1e+`),
		[]byte(`"\u123"`),
		[]byte(`"\uD800"`),
		[]byte(`"\a"`),
		[]byte(`{"a":1} `),
		[]byte(`{"a":1} {}`),
		[]byte(`"\x7f"`),
		[]byte("\"\x7f\""),
		[]byte("\ufeff{}"),
	}
	for _, seed := range extraValidSeeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, src []byte) {
		got := jsonmend.Valid(src)
		std := json.Valid(src)

		if got {
			if !std {
				t.Fatalf("Valid(%q) = true, but encoding/json.Valid = false", src)
			}
			out, err := jsonmend.Repair(string(src))
			if err != nil || out != string(src) {
				t.Fatalf("Valid(%q) = true, but Repair returned (%q, %v)", src, out, err)
			}
		}

		if utf8.Valid(src) && got != std {
			t.Fatalf("Valid(%q) = %v, want %v (encoding/json.Valid on valid UTF-8)", src, got, std)
		}
	})
}
