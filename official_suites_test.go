package jsonmend_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fgn/jsonmend"
)

func jsonSemanticEqual(a, b string) (bool, error) {
	decA := json.NewDecoder(strings.NewReader(a))
	decA.UseNumber()
	var va any
	if err := decA.Decode(&va); err != nil {
		return false, err
	}

	decB := json.NewDecoder(strings.NewReader(b))
	decB.UseNumber()
	var vb any
	if err := decB.Decode(&vb); err != nil {
		return false, err
	}

	return reflect.DeepEqual(va, vb), nil
}

func TestOfficialJSONTestSuite(t *testing.T) {
	t.Parallel()

	const (
		parsingDir   = "official/JSONTestSuite/test_parsing"
		transformDir = "official/JSONTestSuite/test_transform"
	)

	parsingEntries, err := fs.ReadDir(testdataFS, parsingDir)
	if err != nil {
		t.Fatalf("read %s: %v", parsingDir, err)
	}
	transformEntries, err := fs.ReadDir(testdataFS, transformDir)
	if err != nil {
		t.Fatalf("read %s: %v", transformDir, err)
	}

	var parsingFiles []string
	for _, e := range parsingEntries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			parsingFiles = append(parsingFiles, e.Name())
		}
	}
	sort.Strings(parsingFiles)

	var transformFiles []string
	for _, e := range transformEntries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			transformFiles = append(transformFiles, e.Name())
		}
	}
	sort.Strings(transformFiles)

	if len(parsingFiles) != 318 {
		t.Fatalf("expected 318 test_parsing files, got %d", len(parsingFiles))
	}
	if len(transformFiles) != 22 {
		t.Fatalf("expected 22 test_transform files, got %d", len(transformFiles))
	}

	extractOpts := jsonmend.Options{ExtractJSON: true}
	escapeOpts := jsonmend.Options{EscapeControlChars: true}

	var yCount, nCount, iCount int
	var repairOK, extractOK, escapeOK int

	checkRepairVariants := func(t *testing.T, name string, raw []byte) {
		t.Helper()

		str := string(raw)
		if out, err := jsonmend.Repair(str); err == nil {
			repairOK++
			if !json.Valid([]byte(out)) {
				t.Errorf("%s: Repair returned invalid JSON: %q", name, out)
			}
			if !utf8.ValidString(out) {
				t.Errorf("%s: Repair returned invalid UTF-8: %q", name, out)
			}
		}

		if out, err := extractOpts.Repair(str); err == nil {
			extractOK++
			if !json.Valid([]byte(out)) {
				t.Errorf("%s: ExtractJSON.Repair returned invalid JSON: %q", name, out)
			}
			if !utf8.ValidString(out) {
				t.Errorf("%s: ExtractJSON.Repair returned invalid UTF-8: %q", name, out)
			}
		}

		if out, err := escapeOpts.Repair(str); err == nil {
			escapeOK++
			if !json.Valid([]byte(out)) {
				t.Errorf("%s: EscapeControlChars.Repair returned invalid JSON: %q", name, out)
			}
			if !utf8.ValidString(out) {
				t.Errorf("%s: EscapeControlChars.Repair returned invalid UTF-8: %q", name, out)
			}
		}
	}

	for _, name := range parsingFiles {
		raw, err := fs.ReadFile(testdataFS, path.Join(parsingDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}

		valid := jsonmend.Valid(raw)
		switch {
		case strings.HasPrefix(name, "y_"):
			yCount++
			if !valid {
				t.Errorf("y_ file %s: Valid = false, want true", name)
			}
			out, err := jsonmend.Repair(string(raw))
			if err != nil {
				t.Errorf("y_ file %s: Repair error: %v", name, err)
			} else if out != string(raw) {
				t.Errorf("y_ file %s: Repair modified valid JSON:\n got: %q\nwant: %q", name, out, string(raw))
			}
		case strings.HasPrefix(name, "n_"):
			nCount++
			if valid {
				t.Errorf("n_ file %s: Valid = true, want false", name)
			}
		case strings.HasPrefix(name, "i_"):
			iCount++
			want := json.Valid(raw) && utf8.Valid(raw)
			if valid != want {
				t.Errorf("i_ file %s: Valid = %v, want %v (encoding/json.Valid=%v, utf8.Valid=%v)",
					name, valid, want, json.Valid(raw), utf8.Valid(raw))
			}
		default:
			t.Errorf("unexpected prefix in test_parsing: %s", name)
		}

		checkRepairVariants(t, "test_parsing/"+name, raw)
	}

	for _, name := range transformFiles {
		raw, err := fs.ReadFile(testdataFS, path.Join(transformDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		checkRepairVariants(t, "test_transform/"+name, raw)
	}

	if yCount != 95 || nCount != 188 || iCount != 35 {
		t.Fatalf("unexpected category counts: y=%d n=%d i=%d", yCount, nCount, iCount)
	}

	t.Logf("JSONTestSuite: y=%d/95 n=%d/188 i=%d/35 transform=%d/22 | repaired(default=%d extract=%d escape=%d)/%d",
		yCount, nCount, iCount, len(transformFiles), repairOK, extractOK, escapeOK, len(parsingFiles)+len(transformFiles))
}

type josDeJongSuite struct {
	RepairCases []struct {
		Test     string `json:"test"`
		Input    string `json:"input"`
		Expected string `json:"expected"`
	} `json:"repairCases"`
	ThrowCases []struct {
		Test  string `json:"test"`
		Input string `json:"input"`
		Err   string `json:"err"`
	} `json:"throwCases"`
}

func TestOfficialJosDeJongSuite(t *testing.T) {
	t.Parallel()

	raw, err := fs.ReadFile(testdataFS, "official/josdejong_jsonrepair.json")
	if err != nil {
		t.Fatalf("read official/josdejong_jsonrepair.json: %v", err)
	}

	var suite josDeJongSuite
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal josdejong_jsonrepair.json: %v", err)
	}

	if len(suite.RepairCases) != 436 {
		t.Fatalf("expected 436 repairCases, got %d", len(suite.RepairCases))
	}

	exactMatches := 0
	semanticMatches := 0
	wsDiffs := 0

	for idx, tc := range suite.RepairCases {
		got, err := jsonmend.Repair(tc.Input)
		if err != nil {
			t.Errorf("case[%d] %q input=%q: unexpected error: %v (want %q)", idx, tc.Test, tc.Input, err, tc.Expected)
			continue
		}
		if !json.Valid([]byte(got)) {
			t.Errorf("case[%d] %q input=%q: output is not valid JSON: %q", idx, tc.Test, tc.Input, got)
			continue
		}
		if got == tc.Expected {
			exactMatches++
			semanticMatches++
			continue
		}

		eq, eqErr := jsonSemanticEqual(got, tc.Expected)
		if eqErr != nil {
			t.Errorf("case[%d] %q input=%q: semantic compare err=%v\n got: %q\nwant: %q", idx, tc.Test, tc.Input, eqErr, got, tc.Expected)
			continue
		}
		if eq {
			semanticMatches++
			wsDiffs++
			t.Logf("case[%d] %q whitespace-only diff: input=%q got=%q want=%q", idx, tc.Test, tc.Input, got, tc.Expected)
			continue
		}

		t.Errorf("case[%d] %q input=%q: semantic mismatch\n got: %q\nwant: %q", idx, tc.Test, tc.Input, got, tc.Expected)
	}

	throwMatched := 0
	for idx, tc := range suite.ThrowCases {
		got, err := jsonmend.Repair(tc.Input)
		if err != nil {
			throwMatched++
		} else if !json.Valid([]byte(got)) {
			t.Errorf("throwCase[%d] %q input=%q: returned invalid JSON %q", idx, tc.Test, tc.Input, got)
		}
	}

	t.Logf("josdejong suite: exact=%d/%d semantic=%d/%d ws_diffs=%d throw_err=%d/%d",
		exactMatches, len(suite.RepairCases), semanticMatches, len(suite.RepairCases), wsDiffs, throwMatched, len(suite.ThrowCases))
}

func TestOfficialMangiucugnaSuite(t *testing.T) {
	t.Parallel()

	validRaw, err := fs.ReadFile(testdataFS, "official/mangiucugna/valid.json")
	if err != nil {
		t.Fatalf("read valid.json: %v", err)
	}
	if !jsonmend.Valid(validRaw) {
		t.Fatalf("mangiucugna/valid.json: Valid = false, want true")
	}
	repairedValid, err := jsonmend.RepairBytes(validRaw)
	if err != nil {
		t.Fatalf("mangiucugna/valid.json: RepairBytes error: %v", err)
	}
	if !bytes.Equal(repairedValid, validRaw) {
		t.Fatalf("mangiucugna/valid.json: RepairBytes modified valid JSON")
	}

	invalidRaw, err := fs.ReadFile(testdataFS, "official/mangiucugna/invalid.json")
	if err != nil {
		t.Fatalf("read invalid.json: %v", err)
	}
	repairedInvalid, err := jsonmend.RepairBytes(invalidRaw)
	if err != nil {
		t.Fatalf("mangiucugna/invalid.json: RepairBytes error: %v", err)
	}
	if !json.Valid(repairedInvalid) {
		t.Fatalf("mangiucugna/invalid.json: repaired output is not valid JSON")
	}

	casesRaw, err := fs.ReadFile(testdataFS, "official/mangiucugna/cases.json")
	if err != nil {
		t.Fatalf("read cases.json: %v", err)
	}
	var cases []struct {
		File     string `json:"file"`
		Line     int    `json:"line"`
		Input    string `json:"input"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal(casesRaw, &cases); err != nil {
		t.Fatalf("unmarshal cases.json: %v", err)
	}
	if len(cases) != 168 {
		t.Fatalf("expected 168 mangiucugna cases, got %d", len(cases))
	}

	repairedCount := 0
	exactSemantic := 0
	for idx, tc := range cases {
		out, err := jsonmend.Repair(tc.Input)
		if err != nil {
			continue
		}
		repairedCount++
		if !json.Valid([]byte(out)) {
			t.Errorf("mangiucugna case[%d] (%s:%d) input=%q: invalid JSON output: %q", idx, tc.File, tc.Line, tc.Input, out)
		}
		if !utf8.ValidString(out) {
			t.Errorf("mangiucugna case[%d] (%s:%d) input=%q: invalid UTF-8 output: %q", idx, tc.File, tc.Line, tc.Input, out)
		}
		if tc.Expected != "" {
			if eq, err := jsonSemanticEqual(out, tc.Expected); err == nil && eq {
				exactSemantic++
			}
		}
	}

	t.Logf("mangiucugna suite: valid=byte-identical invalid=repaired_valid cases_repaired=%d/%d semantic_match_nonempty=%d",
		repairedCount, len(cases), exactSemantic)
}

func TestUpstreamParityEdgeCases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		// Smarter-than-upstream bracket safety: never corrupt closed strings before container closer
		{"array_single_quoted_open_bracket", `[ '[' ]`, `[ "[" ]`},
		{"array_tight_single_quoted_open_bracket", `['[']`, `["["]`},
		{"object_unquoted_key_open_brace", `{a: "{"}`, `{"a": "{"}`},
		{"object_single_quoted_open_brace", `{a: '{'}`, `{"a": "{"}`},
		{"array_object_open_brace", `[{a: "{"}]`, `[{"a": "{"}]`},

		// Inner quotes before closing brackets and trailing end quote
		{"height_parens", `{ "height": "(5'3")" }`, `{ "height": "(5'3\")" }`},
		{"trailing_double_quote", `"The TV is 72""`, `"The TV is 72\""`},
		{"trailing_double_quote_in_obj", `{"tv": "The TV is 72""}`, `{"tv": "The TV is 72\""}`},
		{"paren_after_paren_end_quote", `"(a)""`, `"(a)\""`},
		{"triple_quote", `"""`, `"\""`},
		{"missing_colon_empty_val", `{"a" ""}`, `{"a": ""}`},
		{"missing_colon_mismatched_single", `{"a" '}`, `{"a": ""}`},
		{"inner_quote_before_bracket_at_end", `{"a": "the list [1, 2"]"}`, `{"a": "the list [1, 2\"]"}`},

		// Leading-decimal numbers, ellipsis safety, and raw leading-zero quoting
		{"leading_dot_3", `.3`, `0.3`},
		{"neg_leading_dot_3", `-.3`, `-0.3`},
		{"bare_dot", `.`, `0.0`},
		{"neg_bare_dot", `-.`, `-0.0`},
		{"leading_dot_exp", `[.2e-3]`, `[0.2e-3]`},
		{"leading_dot_123", `[.123]`, `[0.123]`},
		{"dot_minus_one_not_number", `[.-1]`, `[".-1"]`},
		{"ellipsis_preserved_skip", `[1, 2, ...]`, `[1, 2 ]`},
		{"ellipsis_before_leading_dot", `[..., .3]`, `[ 0.3]`},
		{"root_ellipsis_unquoted", `...`, `"..."`},
		{"dot_identifier", `.env`, `".env"`},
		{"leading_zero_dot_raw", `00.`, `"00."`},
		{"leading_zero_exp_raw", `[05e]`, `["05e"]`},
		{"neg_exp_invalid_quoted", `[-e5],`, `["-e5"]`},
		{"dot_before_exp", `2.e3`, `2.0e3`},
		{"bare_dot_exp", `.e3`, `0.0e3`},

		// HTML entity-quoted strings and strict scoping
		{"entity_upper_hex_double", `&#X22;hello&#X22;`, `"hello"`},
		{"entity_dec_single", `&#39;hello&#39;`, `"hello"`},
		{"entity_hex_single", `&#x27;hello&#x27;`, `"hello"`},
		{"entity_upper_hex_single", `&#X27;hello&#X27;`, `"hello"`},
		{"entity_decoded_backslash_escaped", `&quot;a&#92;b&quot;`, `"a\\b"`},
		{"entity_decoded_ctrl_escaped", `&quot;a&#10;b&#9;c&#13;d&#8;e&#12;f&quot;`, `"a\nb\tc\rd\be\ff"`},
		{"entity_decoded_unicode_emoji", `&quot;a&#x1F600;b&quot;`, `"a😀b"`},
		{"entity_surrogate_rejected_literal", `&quot;a&#xD800;b&quot;`, `"a&#xD800;b"`},
		{"entity_out_of_range_rejected_literal", `&quot;a&#x110000;b&quot;`, `"a&#x110000;b"`},
		{"entity_garbage_digits_rejected_literal", `&quot;a&#34abc;b&quot;`, `"a&#34abc;b"`},
		{"entity_bare_amp_inside", `&quot;a & b&quot;`, `"a & b"`},
		{"entity_trailing_double_quot", `&quot;The TV is 72&quot;&quot;`, `"The TV is 72\""`},
		{"entity_quot_inside_apos", `&apos;he&quot;llo&apos;`, `"he\"llo"`},
		{"entity_apos_inside_quot", `&quot;he&apos;llo&quot;`, `"he'llo"`},
		{"entity_mixed_with_normal_string", `{b: 'AT&amp;T', &quot;a&quot;: 1}`, `{"b": "AT&amp;T", "a": 1}`},
		{"entity_concat", `&quot;hello&quot; + &quot; world&quot;`, `"hello world"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}

	t.Run("entity_control_char_respects_option", func(t *testing.T) {
		t.Parallel()
		for _, in := range []string{`&quot;a&#0;b&quot;`, `&quot;a&#31;b&quot;`} {
			if _, err := jsonmend.Repair(in); !errors.Is(err, jsonmend.ErrInvalidCharacter) {
				t.Fatalf("Repair(%q) err = %v, want ErrInvalidCharacter", in, err)
			}
		}
		esc := jsonmend.Options{EscapeControlChars: true}
		assertRepairWithOptions(t, esc, `&quot;a&#0;b&quot;`, `"a\u0000b"`)
		assertRepairWithOptions(t, esc, `&quot;a&#31;b&quot;`, `"a\u001fb"`)
	})
}

func TestUpstreamParityDoSLinearTime(t *testing.T) {
	t.Parallel()

	t.Run("unclosed_parens_inner_quotes", func(t *testing.T) {
		t.Parallel()
		input := `"` + strings.Repeat("(", 20000) + strings.Repeat(`")`, 10000) + `"`
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Repair failed: %v", err)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("unclosed_parens_inner_quotes (len=%d): %v", len(input), elapsed)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})

	t.Run("unclosed_parens_inner_quotes_bare", func(t *testing.T) {
		t.Parallel()
		input := strings.Repeat("(", 20000) + strings.Repeat(`")`, 10000)
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err == nil && !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("unclosed_parens_inner_quotes_bare (len=%d): %v (err=%v)", len(input), elapsed, err)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})

	t.Run("unclosed_brackets_inner_quotes", func(t *testing.T) {
		t.Parallel()
		input := `"` + strings.Repeat("[", 20000) + strings.Repeat(`"]`, 10000) + `"`
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Repair failed: %v", err)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("unclosed_brackets_inner_quotes (len=%d): %v", len(input), elapsed)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})

	t.Run("many_open_brace_strings_trailing_padding", func(t *testing.T) {
		t.Parallel()
		input := `[` + strings.Repeat(`{a:"{"},`, 5000) + strings.Repeat("1,", 50000) + `]`
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err == nil && !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("many_open_brace_strings_trailing_padding (len=%d): %v (err=%v)", len(input), elapsed, err)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})

	t.Run("repeated_html_quot_entities", func(t *testing.T) {
		t.Parallel()
		input := strings.Repeat("&quot;", 50000)
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err == nil && !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("repeated_html_quot_entities (len=%d): %v (err=%v)", len(input), elapsed, err)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})

	t.Run("repeated_html_entities_inside_string", func(t *testing.T) {
		t.Parallel()
		input := `&quot;` + strings.Repeat("a&amp;", 50000) + `&quot;`
		start := time.Now()
		out, err := jsonmend.Repair(input)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Repair failed: %v", err)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("output is not valid JSON")
		}
		t.Logf("repeated_html_entities_inside_string (len=%d): %v", len(input), elapsed)
		if elapsed > 2*time.Second {
			t.Fatalf("possible quadratic behavior: took %v", elapsed)
		}
	})
}
