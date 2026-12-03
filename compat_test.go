package jsonmend_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fgn/jsonmend"
)

func assertRepairEqual(t *testing.T, input string) {
	t.Helper()

	got, err := jsonmend.Repair(input)
	if err != nil {
		t.Fatalf("Repair(%q) unexpected error: %v", input, err)
	}
	if got != input {
		t.Fatalf("Repair(%q) = %q, want unchanged %q", input, got, input)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("Repair(%q) = %q is not valid RFC 8259 JSON", input, got)
	}
}

func assertRepair(t *testing.T, input, want string) {
	t.Helper()

	got, err := jsonmend.Repair(input)
	if err != nil {
		t.Fatalf("Repair(%q) unexpected error: %v", input, err)
	}
	if got != want {
		t.Fatalf("Repair(%q)\n got: %q\nwant: %q", input, got, want)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("Repair(%q) = %q is not valid RFC 8259 JSON", input, got)
	}
}

func assertRepairWithOptions(t *testing.T, opts jsonmend.Options, input, want string) {
	t.Helper()

	got, err := opts.Repair(input)
	if err != nil {
		t.Fatalf("%+v.Repair(%q) unexpected error: %v", opts, input, err)
	}
	if got != want {
		t.Fatalf("%+v.Repair(%q)\n got: %q\nwant: %q", opts, input, got, want)
	}
	if !json.Valid([]byte(got)) {
		t.Fatalf("%+v.Repair(%q) = %q is not valid RFC 8259 JSON", opts, input, got)
	}
}

func assertRepairError(t *testing.T, opts jsonmend.Options, input string, wantSentinel error, wantPos int) {
	t.Helper()

	got, err := opts.Repair(input)
	if err == nil {
		t.Fatalf("Repair(%q) = %q, nil; want error %v at pos %d", input, got, wantSentinel, wantPos)
	}
	if got != "" {
		t.Fatalf("Repair(%q) returned non-empty string %q alongside error %v", input, got, err)
	}
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("Repair(%q) err = %v; errors.Is(..., %v) is false", input, err, wantSentinel)
	}

	var repairErr *jsonmend.Error
	if !errors.As(err, &repairErr) {
		t.Fatalf("Repair(%q) err type = %T, want *jsonmend.Error", input, err)
	}
	if repairErr.Position != wantPos {
		t.Fatalf("Repair(%q) err.Position = %d, want %d (err: %v)", input, repairErr.Position, wantPos, err)
	}
	if repairErr.Unwrap() != wantSentinel {
		t.Fatalf("Repair(%q) err.Unwrap() = %v, want %v", input, repairErr.Unwrap(), wantSentinel)
	}
}

func TestValidRFC8259Preservation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
	}{
		{"full_object", `{"a":2.3e100,"b":"str","c":null,"d":false,"e":[1,2,3]}`},
		{"whitespace", "  { \n } \t "},
		{"empty_object", "{}"},
		{"spaced_empty_object", "{  }"},
		{"nested_object", `{"a": {}}`},
		{"object_string", `{"a": "b"}`},
		{"object_number", `{"a": 2}`},
		{"empty_array", "[]"},
		{"spaced_empty_array", "[  ]"},
		{"array_numbers", "[1,2,3]"},
		{"array_spaced", "[ 1 , 2 , 3 ]"},
		{"array_nested", "[1,2,[3,4,5]]"},
		{"array_of_object", "[{}]"},
		{"object_of_array", `{"a":[]}`},
		{"mixed_array", `[1, "hi", true, false, null, {}, []]`},
		{"num_int", "23"},
		{"num_zero", "0"},
		{"num_zero_exp", "0e+2"},
		{"num_zero_frac", "0.0"},
		{"num_neg_zero", "-0"},
		{"num_frac", "2.3"},
		{"num_exp", "2300e3"},
		{"num_exp_plus", "2300e+3"},
		{"num_exp_minus", "2300e-3"},
		{"num_neg", "-2"},
		{"num_neg_exp", "2e-3"},
		{"num_frac_exp", "2.3e-3"},
		{"string_plain", `"str"`},
		{"string_all_escapes", "\"\\\"\\\\\\/\\b\\f\\n\\r\\t\""},
		{"string_escaped_unicode_literal", `"\\u260E"`},
		{"keyword_true", "true"},
		{"keyword_false", "false"},
		{"keyword_null", "null"},
		{"delim_empty", `""`},
		{"delim_lbracket", `"["`},
		{"delim_rbracket", `"]"`},
		{"delim_lbrace", `"{"`},
		{"delim_rbrace", `"}"`},
		{"delim_colon", `":"`},
		{"delim_comma", `","`},
		{"unicode_star", `"★"`},
		{"unicode_star_escape", `"\u2605"`},
		{"unicode_emoji", `"😀"`},
		{"unicode_surrogate_pair", `"\ud83d\ude00"`},
		{"unicode_cyrillic", `"айнформация"`},
		{"escaped_unicode_1", `"\\u2605"`},
		{"escaped_unicode_2", `"\\u2605A"`},
		{"escaped_unicode_3", `"\\ud83d\\ude00"`},
		{"unicode_key_star", `{"★":true}`},
		{"unicode_key_escape", `{"\u2605":true}`},
		{"unicode_key_emoji", `{"😀":true}`},
		{"unicode_key_surrogate", `{"\ud83d\ude00":true}`},
		{"json_inside_string", `"{a:b}"`},
		{"comment_inside_string", `"/* foo */"`},
		{"trailing_comma_inside_array_string", `"[1,2,3,]"`},
		{"trailing_comma_inside_obj_string", `"{a:2,}"`},
		{"delimiters_in_array", `[",",":"]`},
		{"normal_multiline_array", "[\n{},\n{}\n]"},
		{"valid_escapes_preserved", `{"message": "He said \"Hello\\World\"\nNext line\tTabbed"}`},
		{"valid_escaped_slashes_preserved", `"\/path\/to\/file"`},
		{"valid_unescaped_slashes_preserved", `"/path/to/file"`},
		{"valid_single_quote_in_string", `"It's working"`},
		{"valid_double_backslash", `"Double\\backslash"`},
		{"valid_unicode_hello", `"\u0048\u0065\u006c\u006c\u006f"`},
		// Critical bug fixes over kaptinlin/jsonrepair:
		{"comma_at_end_of_array_string", `["hello,"]`},
		{"comma_at_end_of_multiple_array_strings", `["hello,","world,"]`},
		{"no_filepath_corruption_hello_newline", `{"msg": "Hello\nWorld\tTest"}`},
		{"no_filepath_corruption_recent_slash", `{"Configuration": "10 req/s\n- Recent deploy\n- History ok\n- see public/notes.txt"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepairEqual(t, tc.input)
		})
	}
}

func TestNoPathHeuristicCorruptionInMalformedJSON(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "truncated_recent_and_slash",
			input: `{"Configuration": "10 req/s\n- Recent deploy\n- History ok`,
			want:  `{"Configuration": "10 req/s\n- Recent deploy\n- History ok"}`,
		},
		{
			name:  "truncated_public_txt_with_newline",
			input: `{"Next Steps": "See public/notes.txt\n- Follow up in 2 weeks`,
			want:  `{"Next Steps": "See public/notes.txt\n- Follow up in 2 weeks"}`,
		},
		{
			name:  "single_quoted_with_valid_escapes_and_path_words",
			input: `{'History': 'Status: clean\nRecent: local/test.txt'}`,
			want:  `{"History": "Status: clean\nRecent: local/test.txt"}`,
		},
		{
			name:  "trailing_comma_with_escaped_slashes_and_newlines",
			input: `{"note": "10 req\/s\n- 2x\/req\n- history\/recent",}`,
			want:  `{"note": "10 req\/s\n- 2x\/req\n- history\/recent"}`,
		},
		{
			name:  "single_quoted_windows_like_valid_escapes",
			input: `{'msg': 'Hello\nWorld\tTest'}`,
			want:  `{"msg": "Hello\nWorld\tTest"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestQuoteNormalizationAndEscapes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"single_quotes_key", "{'a':2}", `{"a":2}`},
		{"single_quotes_both", "{'a':'foo'}", `{"a":"foo"}`},
		{"single_quotes_value", `{"a":'foo'}`, `{"a":"foo"}`},
		{"unquoted_key_single_val", "{a:'foo',b:'bar'}", `{"a":"foo","b":"bar"}`},
		{"smart_double_quotes", "{“a”:“b”}", `{"a":"b"}`},
		{"smart_single_quotes", "{‘a’:‘b’}", `{"a":"b"}`},
		{"backtick_acute_quotes", "{`a´:`b´}", `{"a":"b"}`},
		{"non_norm_lr_single", "\u2018foo\u2019", `"foo"`},
		{"non_norm_lr_double", "\u201Cfoo\u201D", `"foo"`},
		{"non_norm_backtick_acute", "\u0060foo\u00B4", `"foo"`},
		{"non_norm_backtick_apostrophe", "\u0060foo'", `"foo"`},
		{"smart_quote_inside_double", "\"Rounded “ quote\"", "\"Rounded “ quote\""},
		{"smart_quote_inside_single", "'Rounded “ quote'", "\"Rounded “ quote\""},
		{"right_single_inside_double", "\"Rounded ’ quote\"", "\"Rounded ’ quote\""},
		{"right_single_inside_single", "'Rounded ’ quote'", "\"Rounded ’ quote\""},
		{"escaped_double_inside_single", `'Double \" quote'`, `"Double \" quote"`},
		{"smart_single_only_value", "{pattern: '’'}", `{"pattern": "’"}`},
		{"single_quote_in_double", `"foo'bar"`, `"foo'bar"`},
		{"escaped_double_in_double", `"foo\"bar"`, `"foo\"bar"`},
		{"unescaped_double_in_single", `'foo"bar'`, `"foo\"bar"`},
		{"escaped_single_in_single", `'foo\'bar'`, `"foo'bar"`},
		{"escaped_single_in_double", `"foo\'bar"`, `"foo'bar"`},
		{"invalid_escape_stripped", `"\a"`, `"a"`},
		{"escaped_outer_double_quotes", `\"foo\"`, `"foo"`},
		{"escaped_outer_single_quotes", `\'foo\'`, `"foo"`},
		{"escaped_newline_continuation", "\"first\\\nsecond\"", `"first\nsecond"`},
		{"escaped_string_full", `\"hello world\"`, `"hello world"`},
		{"escaped_string_trailing_bs", `\"hello world\`, `"hello world"`},
		{"escaped_string_inner_escaped", `\"hello \\"world\\"\"`, `"hello \"world\""`},
		{"escaped_string_in_array", `[\"hello \\"world\\"\"]`, `["hello \"world\""]`},
		{"escaped_string_in_object", `{\"stringified\": \"hello \\"world\\"\"}`, `{"stringified": "hello \"world\""}`},
		{"escaped_start_unescaped_end", `\"hello"`, `"hello"`},
		{"unescaped_inner_double_quote_1", `"The TV has a 24" screen"`, `"The TV has a 24\" screen"`},
		{"unescaped_inner_double_quote_2", `{"key": "apple "bee" carrot"}`, `{"key": "apple \"bee\" carrot"}`},
		{"missing_comma_after_string_before_num", `["a" 2]`, `["a", 2]`},
		{"missing_comma_truncated", `["a" 2`, `["a", 2]`},
		{"missing_comma_delim_string", `["," 2`, `[",", 2]`},
		{"unescaped_quotes_in_array_item", `["item"with"quotes"]`, `["item\"with\"quotes"]`},
		{"quotes_in_unquoted_key", `{key"with"quotes: "value"}`, `{"key":"with","quotes": "value"}`},
		{"single_quoted_object_with_double", `{'message': 'He said "Hello"'}`, `{"message": "He said \"Hello\""}`},
		{"apostrophe_before_brackets", `{'a':['/it\'s [1,2,]']}`, `{"a":["/it's [1,2,]"]}`},
		{"apostrophe_without_delims", `{'a':'/it\'s'}`, `{"a":"/it's"}`},
		{"apostrophe_no_slash", `{'a':'it\'s'}`, `{"a":"it's"}`},
		{"double_quotes_before_comma_braces", `{"a":["/say \"hi\", {x}",],}`, `{"a":["/say \"hi\", {x}"]}`},
		{"double_quotes_no_delims", `{"a":["/say \"hi\""],}`, `{"a":["/say \"hi\""]}`},
		{"double_quote_no_path_prefix", `{"a":["x \", y"],}`, `{"a":["x \", y"]}`},
		{"escaped_double_in_single_with_path", `{'a':'/say \"hi\", {x}'}`, `{"a":"/say \"hi\", {x}"}`},
		{"unicode_before_escaped_quotes", `{"a":["/说 \"你好\", {x}",],}`, `{"a":["/说 \"你好\", {x}"]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestMissingStartAndEndQuotes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"missing_start_root", `abc"`, `"abc"`},
		{"missing_start_array_first", `[a","b"]`, `["a","b"]`},
		{"missing_start_array_both", `[a",b"]`, `["a","b"]`},
		{"missing_start_obj_first_key", `{a":"foo","b":"bar"}`, `{"a":"foo","b":"bar"}`},
		{"missing_start_obj_second_key", `{"a":"foo",b":"bar"}`, `{"a":"foo","b":"bar"}`},
		{"missing_start_obj_val", `{"a":foo","b":"bar"}`, `{"a":"foo","b":"bar"}`},
		{"missing_end_double", `"abc`, `"abc"`},
		{"missing_end_single", `'abc`, `"abc"`},
		{"missing_end_smart", "\u2018abc", `"abc"`},
		{"missing_end_apostrophe", `"it's working`, `"it's working"`},
		{"missing_end_concat_comment_1", `["abc+/*comment*/"def"]`, `["abcdef"]`},
		{"missing_end_concat_comment_2", `["abc/*comment*/+"def"]`, `["abcdef"]`},
		{"missing_end_comma_comment", `["abc,/*comment*/"def"]`, `["abc","def"]`},
		{"missing_end_colon_time", `"12:20`, `"12:20"`},
		{"missing_end_colon_in_obj", `{"time":"12:20}`, `{"time":"12:20"}`},
		{"missing_end_trailing_colon", `"She said:`, `"She said:"`},
		{"missing_end_trailing_colon_in_obj", `{"text": "She said:`, `{"text": "She said:"}`},
		{"missing_end_array_comma_space", `["hello, world]`, `["hello", "world"]`},
		{"missing_end_array_comma_quoted", `["hello,"world"]`, `["hello","world"]`},
		{"missing_end_obj_simple", `{"a":"b}`, `{"a":"b"}`},
		{"missing_end_obj_comma_next_key", `{"a":"b,"c":"d"}`, `{"a":"b","c":"d"}`},
		{"missing_end_obj_inner_comma", `{"a":"b,c,"d":"e"}`, `{"a":"b,c","d":"e"}`},
		{"missing_end_unquoted_key_inner_comma", `{a:"b,c,"d":"e"}`, `{"a":"b,c","d":"e"}`},
		{"missing_end_hello_world_next", `{"text":"Hello, world,"next":"value"}`, `{"text":"Hello, world","next":"value"}`},
		{"missing_end_multi_comma_next", `{"a":"b,c,d,"e":"f"}`, `{"a":"b,c,d","e":"f"}`},
		{"missing_end_array_num_after", `[1,"hello,world,"2]`, `[1,"hello,world",2]`},
		{"missing_end_escaped_comma", "\"foo\\,\"x", "[\n\"foo\",\"x\"\n]"},
		{"stop_at_return_1", "[\n\"abc,\n\"def\"\n]", "[\n\"abc\",\n\"def\"\n]"},
		{"stop_at_return_2", "[\n\"abc,  \n\"def\"\n]", "[\n\"abc\",  \n\"def\"\n]"},
		{"stop_at_bracket_return", "[\"abc]\n", "[\"abc\"]\n"},
		{"stop_at_bracket_spaces_return", "[\"abc  ]\n", "[\"abc\"  ]\n"},
		{"stop_at_nested_return", "[\n[\n\"abc\n]\n]\n", "[\n[\n\"abc\"\n]\n]\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestUnquotedStringsURLsAndNumbers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		// Unquoted strings and keys
		{"unquoted_word", `abc`, `"abc"`},
		{"unquoted_phrase", `hello world`, `"hello world"`},
		{"unquoted_multi_space", `hello   world`, `"hello   world"`},
		{"unquoted_colon_phrase", `She said: no way`, `"She said: no way"`},
		{"unquoted_func_like_missing_quote", `["This is C(2)", "This is F(3)]`, `["This is C(2)", "This is F(3)"]`},
		{"unquoted_func_like_in_array", `["This is C(2)", This is F(3)]`, `["This is C(2)", "This is F(3)"]`},
		{"unquoted_multiline_obj", "{\nmessage: hello world\n}", "{\n\"message\": \"hello world\"\n}"},
		{"unquoted_key_tight", `{a:2}`, `{"a":2}`},
		{"unquoted_key_spaced", `{a: 2}`, `{"a": 2}`},
		{"unquoted_num_key", `{2: 2}`, `{"2": 2}`},
		{"unquoted_bool_key", `{true: 2}`, `{"true": 2}`},
		{"unquoted_key_multiline", "{\n  a: 2\n}", "{\n  \"a\": 2\n}"},
		{"unquoted_array", `[a,b]`, `["a","b"]`},
		{"unquoted_array_multiline", "[\na,\nb\n]", "[\n\"a\",\n\"b\"\n]"},
		{"unquoted_unknown_symbols", `[1,foo,4]`, `[1,"foo",4]`},
		{"unquoted_key_and_val", `{foo: bar}`, `{"foo": "bar"}`},
		{"unquoted_mixed_num", `foo 2 bar`, `"foo 2 bar"`},
		{"unquoted_val_with_bang", `{greeting: hello world!}`, `{"greeting": "hello world!"}`},
		{"unquoted_val_next_line_key", "{greeting: hello world\nnext: \"line\"}", "{\"greeting\": \"hello world\",\n\"next\": \"line\"}"},
		// URLs (unquoted and missing end quote)
		{"url_https_root", `https://www.example.com/`, `"https://www.example.com/"`},
		{"url_https_obj", `{url:https://www.example.com/}`, `{"url":"https://www.example.com/"}`},
		{"url_https_obj_next", `{url:https://www.example.com/,"id":2}`, `{"url":"https://www.example.com/","id":2}`},
		{"url_https_arr", `[https://www.example.com/]`, `["https://www.example.com/"]`},
		{"url_https_arr_next", `[https://www.example.com/,2]`, `["https://www.example.com/",2]`},
		{"url_uppercase_scheme", `HTTPS://www.example.com/a%20b?q=1`, `"HTTPS://www.example.com/a%20b?q=1"`},
		{"url_uppercase_obj", `{url:HTTPS://www.example.com/a%20b}`, `{"url":"HTTPS://www.example.com/a%20b"}`},
		{"url_http", `{url:http://example.org:8080/a/b}`, `{"url":"http://example.org:8080/a/b"}`},
		{"url_ftp", `{url:ftp://files.example.com/pub}`, `{"url":"ftp://files.example.com/pub"}`},
		{"url_mailto", `{url:mailto://user@example.com}`, `{"url":"mailto://user@example.com"}`},
		{"url_file", `{url:file:///tmp/report.txt}`, `{"url":"file:///tmp/report.txt"}`},
		{"url_data", `{url:data://text/plain;base64,SGVsbG8=}`, `{"url":"data://text/plain;base64,SGVsbG8="}`},
		{"url_irc", `{url:irc://irc.example.org/channel}`, `{"url":"irc://irc.example.org/channel"}`},
		{"url_missing_end_root", `"https://www.example.com/`, `"https://www.example.com/"`},
		{"url_missing_end_obj", `{"url":"https://www.example.com/}`, `{"url":"https://www.example.com/"}`},
		{"url_missing_end_obj_next", `{"url":"https://www.example.com/,"id":2}`, `{"url":"https://www.example.com/","id":2}`},
		{"url_missing_end_arr", `["https://www.example.com/]`, `["https://www.example.com/"]`},
		{"url_missing_end_arr_next", `["https://www.example.com/,2]`, `["https://www.example.com/",2]`},
		// Invalid numbers and UUIDs
		{"invalid_num_es2020", `ES2020`, `"ES2020"`},
		{"invalid_num_semver", `0.0.1`, `"0.0.1"`},
		{"invalid_num_uuid", `746de9ad-d4ff-4c66-97d7-00a92ad46967`, `"746de9ad-d4ff-4c66-97d7-00a92ad46967"`},
		{"invalid_num_double_dot", `234..5`, `"234..5"`},
		{"invalid_num_neg_ident", `-x`, `"-x"`},
		{"invalid_num_in_arr", `[0.0.1,2]`, `["0.0.1",2]`},
		{"invalid_num_spaced_arr", `[2 0.0.1 2]`, `[2, "0.0.1 2"]`},
		{"invalid_num_exp_dot", `2e3.4`, `"2e3.4"`},
		{"iso_date_unquoted", `{"date":2024-10-18T18:35:22.229Z}`, `{"date":"2024-10-18T18:35:22.229Z"}`},
		// Leading zeros
		{"leading_zero_int", `0789`, `"0789"`},
		{"leading_zero_many", `000789`, `"000789"`},
		{"leading_zero_frac", `001.2`, `"001.2"`},
		{"leading_zero_exp", `002e3`, `"002e3"`},
		{"leading_zero_arr", `[0789]`, `["0789"]`},
		{"leading_zero_obj", `{value:0789}`, `{"value":"0789"}`},
		{"leading_zero_neg", `-0789`, `"-0789"`},
		{"leading_zero_neg_arr", `[-0789]`, `["-0789"]`},
		{"leading_zero_neg_obj", `{value:-0789}`, `{"value":"-0789"}`},
		// Truncated numbers
		{"trunc_num_dot", `2.`, `2.0`},
		{"trunc_num_exp", `2e`, `2e0`},
		{"trunc_num_exp_plus", `2e+`, `2e+0`},
		{"trunc_num_exp_minus", `2e-`, `2e-0`},
		{"trunc_num_obj_dot", `{"a":2.}`, `{"a":2.0}`},
		{"trunc_num_obj_exp", `{"a":2e}`, `{"a":2e0}`},
		{"trunc_num_obj_exp_minus", `{"a":2e-}`, `{"a":2e-0}`},
		{"trunc_num_obj_minus", `{"a":-}`, `{"a":-0}`},
		{"trunc_num_arr_exp_comma", `[2e,]`, `[2e0]`},
		{"trunc_num_arr_exp_space", `[2e `, `[2e0] `},
		{"trunc_num_arr_minus_comma", `[-,]`, `[-0]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestUnquotedStringsWithEscapableCharsAlwaysValidJSON(t *testing.T) {
	t.Parallel()

	inputs := []string{
		`{a: foo\bar}`,
		`{a: foo\nbar}`,
		`[hello\world]`,
		`{msg: say "hi"}`,
		`hello\world`,
	}

	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			t.Parallel()
			got, err := jsonmend.Repair(input)
			if err != nil {
				t.Fatalf("Repair(%q) unexpected error: %v", input, err)
			}
			if !json.Valid([]byte(got)) {
				t.Fatalf("Repair(%q) = %q is not valid JSON", input, got)
			}
		})
	}
}

func TestCommentsWhitespaceAndControlChars(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		// Block comments
		{"block_before", "/* foo */ {}", " {}"},
		{"block_after", "{} /* foo */ ", "{}  "},
		{"block_unclosed", "{} /* foo ", "{} "},
		{"block_multiline", "\n/* foo */\n{}", "\n\n{}"},
		{"block_between_fields", `{"a":"foo",/*hello*/"b":"bar"}`, `{"a":"foo","b":"bar"}`},
		{"block_before_bool", `{"flag":/*boolean*/true}`, `{"flag":true}`},
		// Line comments
		{"line_after", "{} // comment", "{} "},
		{"line_between_fields", "{\n\"a\":\"foo\",//hello\n\"b\":\"bar\"\n}", "{\n\"a\":\"foo\",\n\"b\":\"bar\"\n}"},
		// Comments after strings containing delimiters
		{"comment_after_arr_str", `["a"/* foo */]`, `["a"]`},
		{"comment_after_arr_parens", `["(a)"/* foo */]`, `["(a)"]`},
		{"comment_after_arr_bracket", `["a]"/* foo */]`, `["a]"]`},
		{"comment_after_obj_str", `{"a":"b"/* foo */}`, `{"a":"b"}`},
		{"comment_after_obj_parens", `{"a":"(b)"/* foo */}`, `{"a":"(b)"}`},
		// Special Unicode whitespace
		{"ws_nbsp", "{\"a\":\u00a0\"foo\u00a0bar\"}", "{\"a\": \"foo\u00a0bar\"}"},
		{"ws_mongolian", "{\"a\":\u180e\"foo\"}", `{"a": "foo"}`},
		{"ws_zwsp", "{\"a\":\u200b\"foo\"}", `{"a": "foo"}`},
		{"ws_nnbsp", "{\"a\":\u202f\"foo\"}", `{"a": "foo"}`},
		{"ws_mmsp", "{\"a\":\u205f\"foo\"}", `{"a": "foo"}`},
		{"ws_ideographic", "{\"a\":\u3000\"foo\"}", `{"a": "foo"}`},
		{"ws_bom", "{\"a\":\ufeff\"foo\"}", `{"a": "foo"}`},
		// Raw standard control characters always escaped
		{"ctrl_backspace", "\"hello\bworld\"", `"hello\bworld"`},
		{"ctrl_formfeed", "\"hello\fworld\"", `"hello\fworld"`},
		{"ctrl_newline", "\"hello\nworld\"", `"hello\nworld"`},
		{"ctrl_cr", "\"hello\rworld\"", `"hello\rworld"`},
		{"ctrl_tab", "\"hello\tworld\"", `"hello\tworld"`},
		{"ctrl_newline_in_key", "{\"key\nafter\": \"foo\"}", `{"key\nafter": "foo"}`},
		{"ctrl_newline_in_arr", "[\"hello\nworld\"]", `["hello\nworld"]`},
		{"ctrl_newline_in_arr_spaced", "[\"hello\nworld\"  ]", `["hello\nworld"  ]`},
		{"ctrl_newline_in_arr_nl", "[\"hello\nworld\"\n]", "[\"hello\\nworld\"\n]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestEllipsisCommasColonsAndStructure(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		// Ellipsis in arrays
		{"arr_ellipsis_end", `[1,2,3,...]`, `[1,2,3]`},
		{"arr_ellipsis_spaced", `[1, 2, 3, ... ]`, `[1, 2, 3  ]`},
		{"arr_ellipsis_comments", `[1,2,3,/*comment1*/.../*comment2*/]`, `[1,2,3]`},
		{"arr_ellipsis_multiline", "[\n  1,\n  2,\n  3,\n  /*comment1*/  .../*comment2*/\n]", "[\n  1,\n  2,\n  3\n    \n]"},
		{"arr_ellipsis_nested", `{"array":[1,2,3,...]}`, `{"array":[1,2,3]}`},
		{"arr_ellipsis_middle", `[1,2,3,...,9]`, `[1,2,3,9]`},
		{"arr_ellipsis_start", `[...,7,8,9]`, `[7,8,9]`},
		{"arr_ellipsis_start_space", `[..., 7,8,9]`, `[ 7,8,9]`},
		{"arr_ellipsis_only", `[...]`, `[]`},
		{"arr_ellipsis_only_spaced", `[ ... ]`, `[  ]`},
		// Ellipsis in objects
		{"obj_ellipsis_end", `{"a":2,"b":3,...}`, `{"a":2,"b":3}`},
		{"obj_ellipsis_comments", `{"a":2,"b":3,/*comment1*/.../*comment2*/}`, `{"a":2,"b":3}`},
		{"obj_ellipsis_multiline", "{\n  \"a\":2,\n  \"b\":3,\n  /*comment1*/.../*comment2*/\n}", "{\n  \"a\":2,\n  \"b\":3\n  \n}"},
		{"obj_ellipsis_spaced", `{"a":2,"b":3, ... }`, `{"a":2,"b":3  }`},
		{"obj_ellipsis_nested", `{"nested":{"a":2,"b":3, ... }}`, `{"nested":{"a":2,"b":3  }}`},
		{"obj_ellipsis_middle", `{"a":2,"b":3,...,"z":26}`, `{"a":2,"b":3,"z":26}`},
		{"obj_ellipsis_only", `{...}`, `{}`},
		{"obj_ellipsis_only_spaced", `{ ... }`, `{  }`},
		// Leading commas
		{"arr_leading_comma_comments", `[/* a */,/* b */1,2,3]`, `[1,2,3]`},
		{"arr_leading_comma_spaced", `[ , 1,2,3]`, `[  1,2,3]`},
		{"obj_leading_comma", `{,"message": "hi"}`, `{"message": "hi"}`},
		{"obj_leading_comma_comments", `{/* a */,/* b */"message": "hi"}`, `{"message": "hi"}`},
		{"obj_leading_comma_space_before", `{ ,"message": "hi"}`, `{ "message": "hi"}`},
		{"obj_leading_comma_space_after", `{, "message": "hi"}`, `{ "message": "hi"}`},
		// Trailing commas
		{"arr_trailing_comma", `[1,2,3,]`, `[1,2,3]`},
		{"arr_trailing_comma_nl", "[1,2,3,\n]", "[1,2,3\n]"},
		{"arr_trailing_comma_spaces_nl", "[1,2,3,  \n  ]", "[1,2,3  \n  ]"},
		{"arr_trailing_comma_comment", `[1,2,3,/*foo*/]`, `[1,2,3]`},
		{"arr_trailing_comma_nested", `{"array":[1,2,3,]}`, `{"array":[1,2,3]}`},
		{"obj_trailing_comma", `{"a":2,}`, `{"a":2}`},
		{"obj_trailing_comma_spaces", `{"a":2  ,  }`, `{"a":2    }`},
		{"obj_trailing_comma_nl", "{\"a\":2  , \n }", "{\"a\":2   \n }"},
		{"obj_trailing_comma_comments", `{"a":2/*foo*/,/*foo*/}`, `{"a":2}`},
		{"root_trailing_comma_obj", `{},`, `{}`},
		{"root_trailing_comma_num", `4,`, `4`},
		{"root_trailing_comma_num_space", `4 ,`, `4 `},
		{"root_trailing_comma_num_spaces", `4 , `, `4  `},
		{"root_trailing_comma_obj2", `{"a":2},`, `{"a":2}`},
		{"root_trailing_comma_arr", `[1,2,3],`, `[1,2,3]`},
		// Missing commas
		{"arr_missing_comma_objs", `{"array": [{}{}]}`, `{"array": [{},{}]}`},
		{"arr_missing_comma_objs_space", `{"array": [{} {}]}`, `{"array": [{}, {}]}`},
		{"arr_missing_comma_objs_nl", "{\"array\": [{}\n{}]}", "{\"array\": [{},\n{}]}"},
		{"arr_missing_comma_multiline_objs", "{\"array\": [\n{}\n{}\n]}", "{\"array\": [\n{},\n{}\n]}"},
		{"arr_missing_comma_multiline_nums", "{\"array\": [\n1\n2\n]}", "{\"array\": [\n1,\n2\n]}"},
		{"arr_missing_comma_multiline_strs", "{\"array\": [\n\"a\"\n\"b\"\n]}", "{\"array\": [\n\"a\",\n\"b\"\n]}"},
		{"obj_missing_comma_nl", "{\"a\":2\n\"b\":3\n}", "{\"a\":2,\n\"b\":3\n}"},
		{"obj_missing_comma_unquoted", "{\"a\":2\n\"b\":3\nc:4}", "{\"a\":2,\n\"b\":3,\n\"c\":4}"},
		{"obj_missing_comma_unclosed", "{\n  \"firstName\": \"John\"\n  lastName: Smith", "{\n  \"firstName\": \"John\",\n  \"lastName\": \"Smith\"}"},
		{"obj_missing_comma_comment", "{\n  \"firstName\": \"John\" /* comment */ \n  lastName: Smith", "{\n  \"firstName\": \"John\",  \n  \"lastName\": \"Smith\"}"},
		{"obj_comma_after_return", "{\n  \"firstName\": \"John\"\n  ,  lastName: Smith", "{\n  \"firstName\": \"John\",\n  \"lastName\": \"Smith\"}"},
		{"combo_missing_arr_unquoted", "{\"array\": [\na\nb\n]}", "{\"array\": [\n\"a\",\n\"b\"\n]}"},
		{"combo_missing_arr_mixed", "[a,b\nc]", "[\"a\",\"b\",\n\"c\"]"},
		// Missing colons
		{"missing_colon_str", `{"a" "b"}`, `{"a": "b"}`},
		{"missing_colon_num", `{"a" 2}`, `{"a": 2}`},
		{"missing_colon_true", `{"a" true}`, `{"a": true}`},
		{"missing_colon_false", `{"a" false}`, `{"a": false}`},
		{"missing_colon_null", `{"a" null}`, `{"a": null}`},
		{"missing_colon_tight", `{"a"2}`, `{"a":2}`},
		{"missing_colon_multiline", "{\n\"a\" \"b\"\n}", "{\n\"a\": \"b\"\n}"},
		{"missing_colon_single_val", `{"a" 'b'}`, `{"a": "b"}`},
		{"missing_colon_single_both", `{'a' 'b'}`, `{"a": "b"}`},
		{"missing_colon_smart_both", `{“a” “b”}`, `{"a": "b"}`},
		{"missing_colon_unquoted_key_single", `{a 'b'}`, `{"a": "b"}`},
		{"missing_colon_unquoted_key_smart", `{a “b”}`, `{"a": "b"}`},
		// Missing object values
		{"missing_val_close", `{"a":}`, `{"a":null}`},
		{"missing_val_comma", `{"a":,"b":2}`, `{"a":null,"b":2}`},
		{"missing_val_eof", `{"a":`, `{"a":null}`},
		// Missing / redundant closing braces & brackets
		{"missing_close_obj_empty", `{`, `{}`},
		{"missing_close_obj_kv", `{"a":2`, `{"a":2}`},
		{"missing_close_obj_trailing_comma", `{"a":2,`, `{"a":2}`},
		{"missing_close_obj_nested", `{"a":{"b":2}`, `{"a":{"b":2}}`},
		{"missing_close_obj_multiline", "{\n  \"a\":{\"b\":2\n}", "{\n  \"a\":{\"b\":2\n}}"},
		{"missing_close_obj_in_arr", `[{"b":2]`, `[{"b":2}]`},
		{"missing_close_obj_in_arr_nl", "[{\"b\":2\n]", "[{\"b\":2}\n]"},
		{"missing_close_obj_adjacent", `[{"i":1{"i":2}]`, `[{"i":1},{"i":2}]`},
		{"missing_close_obj_comma_adjacent", `[{"i":1,{"i":2}]`, `[{"i":1},{"i":2}]`},
		{"redundant_close_brace", `{"a": 1}}`, `{"a": 1}`},
		{"redundant_close_mixed", `{"a": 1}}]}`, `{"a": 1}`},
		{"redundant_close_spaced", `{"a": 1 }  }  ]  }  `, `{"a": 1 }        `},
		{"wrong_close_bracket_for_obj", `{"a":2]`, `{"a":2}`},
		{"wrong_close_comma_bracket", `{"a":2,]`, `{"a":2}`},
		{"double_close_empty_obj", `{}}`, `{}`},
		{"wrong_close_brace_for_arr", `[2,}`, `[2]`},
		{"wrong_close_empty_arr", `[}`, `[]`},
		{"wrong_close_empty_obj", `{]`, `{}`},
		{"missing_close_arr_empty", `[`, `[]`},
		{"missing_close_arr_items", `[1,2,3`, `[1,2,3]`},
		{"missing_close_arr_comma", `[1,2,3,`, `[1,2,3]`},
		{"missing_close_arr_nested", `[[1,2,3,`, `[[1,2,3]]`},
		{"missing_close_arr_in_obj", "{\n\"values\":[1,2,3\n}", "{\n\"values\":[1,2,3]\n}"},
		{"missing_close_arr_and_obj", "{\n\"values\":[1,2,3\n", "{\n\"values\":[1,2,3]}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestTruncatedJSONAndEscapes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"trunc_string", `"foo`, `"foo"`},
		{"trunc_arr_open", `[`, `[]`},
		{"trunc_arr_str", `["foo`, `["foo"]`},
		{"trunc_arr_str_closed", `["foo"`, `["foo"]`},
		{"trunc_arr_comma", `["foo",`, `["foo"]`},
		{"trunc_obj_val", `{"foo":"bar"`, `{"foo":"bar"}`},
		{"trunc_obj_val_str", `{"foo":"bar`, `{"foo":"bar"}`},
		{"trunc_obj_colon", `{"foo":`, `{"foo":null}`},
		{"trunc_obj_key", `{"foo"`, `{"foo":null}`},
		{"trunc_obj_key_unclosed", `{"foo`, `{"foo":null}`},
		{"trunc_unicode_2", `{"foo":"bar\u20`, `{"foo":"bar"}`},
		{"trunc_unicode_0", `"\u`, `""`},
		{"trunc_unicode_1", `"\u2`, `""`},
		{"trunc_unicode_3", `"\u260`, `""`},
		{"trunc_unicode_4", `"\u2605`, `"\u2605"`},
		{"trunc_unicode_key", `{"s \ud`, `{"s": null}`},
		{"trunc_apostrophe_msg", `{"message": "it's working`, `{"message": "it's working"}`},
		{"trunc_comma_no_space", `{"text":"Hello Sergey,I hop`, `{"text":"Hello Sergey,I hop"}`},
		{"trunc_multi_comma_apostrophe", `{"message": "with, multiple, commas, you see?`, `{"message": "with, multiple, commas, you see?"}`},
		{"trunc_trailing_backslash_obj", `{"message": "hello world\`, `{"message": "hello world"}`},
		{"trunc_trailing_backslash_arr", `["item1", "item2", "incomplete\`, `["item1", "item2", "incomplete"]`},
		{"trunc_trailing_backslash_nested", `{"nested": {"value": "end with backslash\`, `{"nested": {"value": "end with backslash"}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestPythonAndJSKeywords(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"python_true", `True`, `true`},
		{"python_false", `False`, `false`},
		{"python_none", `None`, `null`},
		{"js_undefined_obj", `{"a":undefined}`, `{"a":null}`},
		{"js_undefined_arr", `[undefined]`, `[null]`},
		{"js_undefined_root", `undefined`, `null`},
		{"prefix_true", `trueValue`, `"trueValue"`},
		{"prefix_false", `falsehood`, `"falsehood"`},
		{"prefix_null", `nullValue`, `"nullValue"`},
		{"prefix_none", `NoneType`, `"NoneType"`},
		{"prefix_python_true_in_obj", `{value: TrueValue}`, `{"value": "TrueValue"}`},
		{"prefix_in_arr", `[nullValue,falsehood]`, `["nullValue","falsehood"]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestConcatenatedStrings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"basic", `"hello" + " world"`, `"hello world"`},
		{"multiline", "\"hello\" +\n \" world\"", `"hello world"`},
		{"three_parts", `"a"+"b"+"c"`, `"abc"`},
		{"with_comment", `"hello" + /*comment*/ " world"`, `"hello world"`},
		{"single_quotes_in_obj", "{\n  \"greeting\": 'hello' +\n 'world'\n}", "{\n  \"greeting\": \"helloworld\"\n}"},
		{"empty_middle", `"hello" + "" + " world"`, `"hello world"`},
		{"missing_end_quote_before_plus", "\"hello +\n \" world\"", `"hello world"`},
		{"truncated_after_plus", `"hello +`, `"hello"`},
		{"truncated_after_plus_arr", `["hello +]`, `["hello"]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestMongoDBAndJSONPWrappers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"mongo_number_long_str", `NumberLong("2")`, `"2"`},
		{"mongo_object_id", `{"_id":ObjectId("123")}`, `{"_id":"123"}`},
		{
			name: "mongo_full_document",
			input: `
		{
			"_id" : ObjectId("123"),
			"isoDate" : ISODate("2012-12-19T06:01:17.171Z"),
			"regularNumber" : 67,
			"long" : NumberLong("2"),
			"long2" : NumberLong(2),
			"int" : NumberInt("3"),
			"int2" : NumberInt(3),
			"decimal" : NumberDecimal("4"),
			"decimal2" : NumberDecimal(4)
		}`,
			want: `
		{
			"_id" : "123",
			"isoDate" : "2012-12-19T06:01:17.171Z",
			"regularNumber" : 67,
			"long" : "2",
			"long2" : 2,
			"int" : "3",
			"int2" : 3,
			"decimal" : "4",
			"decimal2" : 4
		}`,
		},
		{"jsonp_obj", "callback_123({});", "{}"},
		{"jsonp_nbsp", "callback_123\u00a0({});", "{}"},
		{"jsonp_arr", "callback_123([]);", "[]"},
		{"jsonp_num", "callback_123(2);", "2"},
		{"jsonp_str", `callback_123("foo");`, `"foo"`},
		{"jsonp_null", "callback_123(null);", "null"},
		{"jsonp_true", "callback_123(true);", "true"},
		{"jsonp_false", "callback_123(false);", "false"},
		{"jsonp_no_semi", "callback({})", "{}"},
		{"jsonp_comment_space", "/* foo bar */ callback_123 ({})", " {}"},
		{"jsonp_comment_nl", "/* foo bar */\ncallback_123({})", "\n{}"},
		{"jsonp_inner_spaces", "/* foo bar */ callback_123 (  {}  )", "   {}  "},
		{"jsonp_surrounding_spaces", "  /* foo bar */   callback_123({});  ", "     {}  "},
		{"jsonp_multiline_comment", "\n/* foo\nbar */\ncallback_123 ({});\n\n", "\n\n{}\n\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}

	t.Run("jsonp_non_matching_brace", func(t *testing.T) {
		t.Parallel()
		assertRepairError(t, jsonmend.Options{}, `callback {}`, jsonmend.ErrUnexpectedCharacter, 9)
	})

	t.Run("jsonp_propagates_inner_error", func(t *testing.T) {
		t.Parallel()
		assertRepairError(t, jsonmend.Options{}, `callback({"a":"\uZZZ"});`, jsonmend.ErrInvalidUnicode, 15)
	})
}

func TestRegexLiterals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"plain", `{regex: /standalone-styles.css/}`, `{"regex": "/standalone-styles.css/"}`},
		{"with_flags", `{regex: /standalone-styles.css/gi}`, `{"regex": "/standalone-styles.css/gi"}`},
		{"char_class_slash", `{regex: /[/]/g}`, `{"regex": "/[/]/g"}`},
		{"escaped_slash", `{regex: /with escape char \/ [a-z]_/}`, `{"regex": "/with escape char \\/ [a-z]_/"}`},
		{"root_regex", `/[a-z]_/`, `"/[a-z]_/"`},
		{"escaped_backslash", `/\\/`, `"/\\\\/"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}

	t.Run("xss_quote_escaping", func(t *testing.T) {
		t.Parallel()

		input := `/foo"; console.log(-1); "/`
		repaired, err := jsonmend.Repair(input)
		if err != nil {
			t.Fatalf("Repair(%q) unexpected error: %v", input, err)
		}
		want := `"/foo\"; console.log(-1); \"/"`
		if repaired != want {
			t.Fatalf("Repair(%q) = %q, want %q", input, repaired, want)
		}
		var decoded string
		if err := json.Unmarshal([]byte(repaired), &decoded); err != nil {
			t.Fatalf("json.Unmarshal(%q) failed: %v", repaired, err)
		}
		if decoded != input {
			t.Fatalf("decoded regex = %q, want %q", decoded, input)
		}
	})
}

func TestMarkdownFencedCodeBlocks(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"bare_fence", "```\n{\"a\":\"b\"}\n```", "\n{\"a\":\"b\"}\n"},
		{"json_fence", "```json\n{\"a\":\"b\"}\n```", "\n{\"a\":\"b\"}\n"},
		{"unclosed_fence", "```\n{\"a\":\"b\"}\n", "\n{\"a\":\"b\"}\n"},
		{"closing_only_fence", "\n{\"a\":\"b\"}\n```", "\n{\"a\":\"b\"}\n"},
		{"inline_fence", "```{\"a\":\"b\"}```", "{\"a\":\"b\"}"},
		{"array_fence", "```\n[1,2,3]\n```", "\n[1,2,3]\n"},
		{"python_fence", "```python\n{\"a\":\"b\"}\n```", "\n{\"a\":\"b\"}\n"},
		{"json_nbsp_fence", "```json\u00a0\n{\"a\":\"b\"}\n```", " \n{\"a\":\"b\"}\n"},
		{"surrounding_ws_fence", "\n ```json\n{\"a\":\"b\"}\n```\n  ", "\n \n{\"a\":\"b\"}\n\n  "},
		{"bracket_wrapped_bare", "[```\n{\"a\":\"b\"}\n```]", "\n{\"a\":\"b\"}\n"},
		{"bracket_wrapped_json", "[```json\n{\"a\":\"b\"}\n```]", "\n{\"a\":\"b\"}\n"},
		{"brace_wrapped_bare", "{```\n{\"a\":\"b\"}\n```}", "\n{\"a\":\"b\"}\n"},
		{"brace_wrapped_json", "{```json\n{\"a\":\"b\"}\n```}", "\n{\"a\":\"b\"}\n"},
		{"mixed_modes_in_fence", "```json\n{items: [1 2], text: 'hello' + \" world\", regex: /foo/i}\n```", "\n{\"items\": [1, 2], \"text\": \"hello world\", \"regex\": \"/foo/i\"}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestNDJSONAndCommaSeparatedLists(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"ndjson_comments", "/* 1 */\n{}\n\n/* 2 */\n{}\n\n/* 3 */\n{}\n", "[\n\n{},\n\n\n{},\n\n\n{}\n\n]"},
		{"ndjson_commas", "/* 1 */\n{},\n\n/* 2 */\n{},\n\n/* 3 */\n{}\n", "[\n\n{},\n\n\n{},\n\n\n{}\n\n]"},
		{"ndjson_trailing_comma", "/* 1 */\n{},\n\n/* 2 */\n{},\n\n/* 3 */\n{},\n", "[\n\n{},\n\n\n{},\n\n\n{}\n\n]"},
		{"csv_nums", "1,2,3", "[\n1,2,3\n]"},
		{"csv_nums_trailing", "1,2,3,", "[\n1,2,3\n]"},
		{"nl_nums_2", "1\n2", "[\n1,\n2\n]"},
		{"nl_nums_3", "1\n2\n3", "[\n1,\n2,\n3\n]"},
		{"nl_nums_trailing_nl", "1\n2\n", "[\n1,\n2\n\n]"},
		{"nl_words", "a\nb", "[\n\"a\",\n\"b\"\n]"},
		{"csv_words", "a,b", "[\n\"a\",\"b\"\n]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepair(t, tc.input, tc.want)
		})
	}
}

func TestSentinelErrorsAndErrorType(t *testing.T) {
	t.Parallel()

	t.Run("error_methods", func(t *testing.T) {
		t.Parallel()

		withUnderlying := &jsonmend.Error{
			Message:  "parse failed",
			Position: 12,
			Err:      jsonmend.ErrUnexpectedCharacter,
		}
		wantWith := "parse failed at position 12: unexpected character"
		if withUnderlying.Error() != wantWith {
			t.Fatalf("Error() = %q, want %q", withUnderlying.Error(), wantWith)
		}
		if withUnderlying.Unwrap() != jsonmend.ErrUnexpectedCharacter {
			t.Fatalf("Unwrap() = %v, want %v", withUnderlying.Unwrap(), jsonmend.ErrUnexpectedCharacter)
		}
		if !errors.Is(withUnderlying, jsonmend.ErrUnexpectedCharacter) {
			t.Fatalf("errors.Is failed for wrapped sentinel")
		}

		withoutUnderlying := &jsonmend.Error{
			Message:  "parse failed",
			Position: 12,
		}
		wantWithout := "parse failed at position 12"
		if withoutUnderlying.Error() != wantWithout {
			t.Fatalf("Error() = %q, want %q", withoutUnderlying.Error(), wantWithout)
		}
		if withoutUnderlying.Unwrap() != nil {
			t.Fatalf("Unwrap() = %v, want nil", withoutUnderlying.Unwrap())
		}
	})

	cases := []struct {
		name         string
		input        string
		wantSentinel error
		wantPos      int
	}{
		{"empty", "", jsonmend.ErrUnexpectedEnd, 0},
		{"comma_only", ",", jsonmend.ErrUnexpectedEnd, 1},
		{"object_key_expected", `{:2}`, jsonmend.ErrObjectKeyExpected, 1},
		{"colon_expected_comma", `{"a",`, jsonmend.ErrColonExpected, 4},
		{"colon_expected_bracket", `{"a" ]`, jsonmend.ErrColonExpected, 5},
		{"unexpected_char_brace", `{"a":2}{}`, jsonmend.ErrUnexpectedCharacter, 7},
		{"unexpected_char_ident", `{"a":2}foo`, jsonmend.ErrUnexpectedCharacter, 7},
		{"unexpected_char_after_word", `foo [`, jsonmend.ErrUnexpectedCharacter, 4},
		{"invalid_unicode_short_0", `"\u"`, jsonmend.ErrInvalidUnicode, 1},
		{"invalid_unicode_short_2", `"\u26"`, jsonmend.ErrInvalidUnicode, 1},
		{"invalid_unicode_hex_1", `"\uZ000"`, jsonmend.ErrInvalidUnicode, 1},
		{"invalid_unicode_hex_unclosed", `"\uZ000`, jsonmend.ErrInvalidUnicode, 1},
		{"invalid_unicode_xyz", `"\uXYZ"`, jsonmend.ErrInvalidUnicode, 1},
		{"invalid_unicode_in_array", `["\uZ000"]`, jsonmend.ErrInvalidUnicode, 2},
		{"invalid_unicode_in_key", `{"\uZ000":1}`, jsonmend.ErrInvalidUnicode, 2},
		{"invalid_unicode_in_val", `{"a":"\uZ000"}`, jsonmend.ErrInvalidUnicode, 6},
		{"invalid_unicode_ndjson_tail", "1\n\"\\uZ000\"", jsonmend.ErrInvalidUnicode, 3},
		{"invalid_ctrl_nul", "\"abc\u0000\"", jsonmend.ErrInvalidCharacter, 4},
		{"invalid_ctrl_unit_sep", "\"abc\u001f\"", jsonmend.ErrInvalidCharacter, 4},
		// Byte-offset check with 3-byte UTF-8 rune ("★" = 3 bytes, followed by '{' at byte 9).
		{"utf8_byte_offset", `{"★":1}{}`, jsonmend.ErrUnexpectedCharacter, 9},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepairError(t, jsonmend.Options{}, tc.input, tc.wantSentinel, tc.wantPos)
		})
	}
}

type depthCase struct {
	name         string
	open         string
	close        string
	empty        string
	openerOffset int
	unwrap       bool
}

var depthCases = []depthCase{
	{name: "arrays", open: "[", close: "]", empty: "[]"},
	{name: "objects", open: `{"a":`, close: "}", empty: "{}"},
	{name: "functions", open: "f(", close: ")", openerOffset: 1, unwrap: true},
}

func (dc depthCase) build(depth int, closed bool) (input, want string) {
	prefix := strings.Repeat(dc.open, depth)
	suffix := strings.Repeat(dc.close, depth)
	input = prefix + "0"
	if closed {
		input += suffix
	}
	want = prefix + "0" + suffix
	if dc.unwrap {
		want = "0"
	}
	return input, want
}

func (dc depthCase) buildEmpty(depth int) string {
	return strings.Repeat(dc.open, depth-1) + dc.empty + strings.Repeat(dc.close, depth-1)
}

func (dc depthCase) exceededPosition(depth int) int {
	return len(dc.open)*depth + dc.openerOffset
}

func TestMaxDepthBoundaries(t *testing.T) {
	t.Parallel()

	configs := []struct {
		name  string
		opts  jsonmend.Options
		limit int
	}{
		{"custom_5", jsonmend.Options{MaxDepth: 5}, 5},
		{"default_zero", jsonmend.Options{}, jsonmend.DefaultMaxDepth},
		{"default_negative", jsonmend.Options{MaxDepth: -1}, jsonmend.DefaultMaxDepth},
	}

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			t.Parallel()

			for _, dc := range depthCases {
				t.Run(dc.name, func(t *testing.T) {
					t.Parallel()

					// Exact limit with scalar leaf (closed and truncated).
					for _, closed := range []bool{true, false} {
						input, want := dc.build(cfg.limit, closed)
						assertRepairWithOptions(t, cfg.opts, input, want)
					}

					// Exceeding limit by 1 with scalar leaf (closed and truncated).
					for _, closed := range []bool{true, false} {
						input, _ := dc.build(cfg.limit+1, closed)
						assertRepairError(t, cfg.opts, input, jsonmend.ErrMaxDepthExceeded, dc.exceededPosition(cfg.limit))
					}

					// Empty inner container at exact limit vs limit+1.
					if dc.empty != "" {
						okEmpty := dc.buildEmpty(cfg.limit)
						assertRepairWithOptions(t, cfg.opts, okEmpty, okEmpty)

						tooDeepEmpty := dc.buildEmpty(cfg.limit + 1)
						assertRepairError(t, cfg.opts, tooDeepEmpty, jsonmend.ErrMaxDepthExceeded, dc.exceededPosition(cfg.limit))
					}
				})
			}

			// NDJSON entries: first entry is root (no wrapper), while second/later entries
			// trigger the outer NDJSON `[...]` wrapper (depth 1), so nested entries have
			// budget `cfg.limit - 1`.
			t.Run("ndjson_first", func(t *testing.T) {
				t.Parallel()
				input := strings.Repeat("[", cfg.limit+1)
				assertRepairError(t, cfg.opts, input, jsonmend.ErrMaxDepthExceeded, cfg.limit)
			})
			for _, np := range []struct {
				name   string
				prefix string
			}{
				{"second", "0\n"},
				{"later", "0\n1\n"},
			} {
				t.Run("ndjson_"+np.name, func(t *testing.T) {
					t.Parallel()

					okInput := np.prefix + strings.Repeat("[", cfg.limit-1)
					got, err := cfg.opts.Repair(okInput)
					if err != nil {
						t.Fatalf("NDJSON within limit (%d) failed: %v", cfg.limit, err)
					}
					if !cfg.opts.Valid([]byte(got)) || !json.Valid([]byte(got)) {
						t.Fatalf("NDJSON within limit output invalid: len=%d", len(got))
					}
					if got2, err2 := cfg.opts.Repair(got); err2 != nil || got2 != got {
						t.Fatalf("NDJSON output not idempotent under %+v: err=%v", cfg.opts, err2)
					}

					overInput := np.prefix + strings.Repeat("[", cfg.limit)
					assertRepairError(t, cfg.opts, overInput, jsonmend.ErrMaxDepthExceeded, len(np.prefix)+cfg.limit-1)
				})
			}

			t.Run("ndjson_item1_plus_wrapper_exceeds_limit", func(t *testing.T) {
				t.Parallel()
				input := strings.Repeat("[", cfg.limit) + strings.Repeat("]", cfg.limit) + "\n1"
				got, err := cfg.opts.Repair(input)
				if !errors.Is(err, jsonmend.ErrMaxDepthExceeded) {
					t.Fatalf("Repair(depth=%d + \\n1) = (len=%d, %v), want ErrMaxDepthExceeded", cfg.limit, len(got), err)
				}
			})
		})
	}

	t.Run("ndjson_max_depth_1_and_2", func(t *testing.T) {
		t.Parallel()

		opts1 := jsonmend.Options{MaxDepth: 1}
		if _, err := opts1.Repair("[1]\n[2]"); !errors.Is(err, jsonmend.ErrMaxDepthExceeded) {
			t.Fatalf("MaxDepth(1).Repair([1]\\n[2]) err = %v, want ErrMaxDepthExceeded", err)
		}
		out1, err := opts1.Repair("1\n2")
		if err != nil || out1 != "[\n1,\n2\n]" {
			t.Fatalf("MaxDepth(1).Repair(1\\n2) = (%q, %v), want ([\\n1,\\n2\\n], nil)", out1, err)
		}
		if !opts1.Valid([]byte(out1)) {
			t.Fatalf("MaxDepth(1).Valid(%q) = false, want true", out1)
		}
		if out1Again, err := opts1.Repair(out1); err != nil || out1Again != out1 {
			t.Fatalf("MaxDepth(1) not idempotent on %q: (%q, %v)", out1, out1Again, err)
		}

		opts2 := jsonmend.Options{MaxDepth: 2}
		out2, err := opts2.Repair("[1]\n[2]")
		if err != nil || out2 != "[\n[1],\n[2]\n]" {
			t.Fatalf("MaxDepth(2).Repair([1]\\n[2]) = (%q, %v), want ([\\n[1],\\n[2]\\n], nil)", out2, err)
		}
		if !opts2.Valid([]byte(out2)) {
			t.Fatalf("MaxDepth(2).Valid(%q) = false, want true", out2)
		}
		if out2Again, err := opts2.Repair(out2); err != nil || out2Again != out2 {
			t.Fatalf("MaxDepth(2) not idempotent on %q: (%q, %v)", out2, out2Again, err)
		}
	})
}

func TestLinearUnwindingTrailingWhitespaceDoS(t *testing.T) {
	t.Parallel()

	// Exactness across small and deferred (>32-byte heldWS) trailing whitespace.
	ws64 := strings.Repeat(" ", 64)
	assertRepair(t, strings.Repeat("[", 5)+strings.Repeat(" ", 4), "[[[[[]]]]]    ")
	assertRepair(t, strings.Repeat("[", 5)+ws64, "[[[[[]]]]]"+ws64)
	assertRepair(t, strings.Repeat("[", 5)+ws64+"}", "[[[[[]]]]]"+ws64)
	assertRepair(t, strings.Repeat("{a:", 5)+"1"+ws64, strings.Repeat(`{"a":`, 5)+"1"+strings.Repeat("}", 5)+ws64)

	// Prefix preservation when heldWS path activates in AppendRepair.
	prefix := []byte("KEEP_PREFIX:")
	dst := make([]byte, len(prefix), len(prefix)+128)
	copy(dst, prefix)
	out, err := jsonmend.AppendRepair(dst, []byte(strings.Repeat("[", 5)+ws64))
	if err != nil {
		t.Fatalf("AppendRepair heldWS error: %v", err)
	}
	if !bytes.HasPrefix(out, prefix) || string(out[len(prefix):]) != "[[[[[]]]]]"+ws64 {
		t.Fatalf("AppendRepair heldWS corrupted prefix or output: %q", out)
	}

	// O(n) wall-time regression for deep unclosed containers + 100KB trailing whitespace.
	const (
		deep   = 9999
		wsLen  = 100000
		budget = 500 * time.Millisecond
	)
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "arrays_spaces",
			input: strings.Repeat("[", deep) + strings.Repeat(" ", wsLen),
			want:  strings.Repeat("[", deep) + strings.Repeat("]", deep) + strings.Repeat(" ", wsLen),
		},
		{
			name:  "arrays_newlines",
			input: strings.Repeat("[", deep) + strings.Repeat("\n", wsLen),
			want:  strings.Repeat("[", deep) + strings.Repeat("]", deep) + strings.Repeat("\n", wsLen),
		},
		{
			name:  "objects_spaces",
			input: strings.Repeat("{a:", deep) + "1" + strings.Repeat(" ", wsLen),
			want:  strings.Repeat(`{"a":`, deep) + "1" + strings.Repeat("}", deep) + strings.Repeat(" ", wsLen),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			got, err := jsonmend.Repair(tc.input)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("Repair(%s) unexpected error: %v", tc.name, err)
			}
			if got != tc.want {
				t.Fatalf("Repair(%s) len=%d, want len=%d", tc.name, len(got), len(tc.want))
			}
			if !json.Valid([]byte(got)) {
				t.Fatalf("Repair(%s) produced invalid JSON", tc.name)
			}
			if elapsed > budget {
				t.Fatalf("Repair(%s) took %v (> %v budget; quadratic regression?)", tc.name, elapsed, budget)
			}
		})
	}

	// O(n) wall-time regression for ExtractJSON fence-comment and repeated-fence inputs.
	extractCases := []struct {
		name  string
		input string
	}{
		{"extract_fence_comment_100kb", strings.Repeat("```a/*\n", 99999/7) + "*/ x"},
		{"extract_repeated_fences_150kb", strings.Repeat("```a ", 10000) + strings.Repeat("x", 100000)},
	}
	extractOpts := jsonmend.Options{ExtractJSON: true}
	for _, tc := range extractCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			got, err := extractOpts.Repair(tc.input)
			elapsed := time.Since(start)
			if err == nil && !json.Valid([]byte(got)) {
				t.Fatalf("ExtractJSON.Repair(%s) returned invalid JSON", tc.name)
			}
			if elapsed > budget {
				t.Fatalf("ExtractJSON.Repair(%s) took %v (> %v budget; quadratic regression?)", tc.name, elapsed, budget)
			}
		})
	}
}

func TestExtractJSONOption(t *testing.T) {
	t.Parallel()

	opts := jsonmend.Options{ExtractJSON: true}

	t.Run("already_valid_fast_path", func(t *testing.T) {
		t.Parallel()
		input := `{"ok":true,"items":[1,2,3]}`
		assertRepairWithOptions(t, opts, input, input)
	})

	cases := []struct {
		name     string
		input    string
		wantJSON string
	}{
		{
			name:     "prose_around_fenced_json",
			input:    "Sure! Here is the JSON you asked for:\n\n```json\n{\"name\": \"Alice\", \"age\": 30}\n```\n\nHope that helps!",
			wantJSON: `{"name":"Alice","age":30}`,
		},
		{
			name:     "prose_around_bare_fence",
			input:    "Result:\n```\n[1, 2, 3,]\n```\nDone.",
			wantJSON: `[1,2,3]`,
		},
		{
			name:     "prose_around_raw_object",
			input:    "Here is the output: {\"status\": \"ok\", \"count\": 2} and some trailing explanation.",
			wantJSON: `{"status":"ok","count":2}`,
		},
		{
			name:     "prose_around_raw_array",
			input:    "Found items: [\"a\", \"b\", \"c\"] (total 3).",
			wantJSON: `["a","b","c"]`,
		},
		{
			name:     "truncated_json_inside_prose",
			input:    "Analysis:\n{\"summary\": \"Service handles 10 req/s\\n- recent start\", \"ok\": true",
			wantJSON: `{"summary":"Service handles 10 req/s\n- recent start","ok":true}`,
		},
		{
			name:     "malformed_fenced_json_inside_prose",
			input:    "Output below:\n```json\n{active: True, note: 'line1\\nline2',}\n```\nThanks!",
			wantJSON: `{"active":true,"note":"line1\nline2"}`,
		},
		{
			name:     "fenced_block_preferred_over_earlier_prose_braces",
			input:    "Template syntax uses {placeholder} markers. Here is the actual JSON:\n```json\n{\"ok\": true, \"n\": 42}\n```\nEnd.",
			wantJSON: `{"ok":true,"n":42}`,
		},
		{
			name:     "json_fence_preferred_over_earlier_other_fence",
			input:    "Example:\n```python\nx = 1\n```\nJSON output:\n```json\n{\"picked\": \"json\"}\n```",
			wantJSON: `{"picked":"json"}`,
		},
		{
			name:     "jsonc_fence",
			input:    "Config:\n```jsonc\n{/* comment */ \"a\": 1,}\n```\nDone.",
			wantJSON: `{"a":1}`,
		},
		{
			name:     "empty_json_fence_before_real_json_fence",
			input:    "```json\n```\n```json\n{\"a\": 1}\n```",
			wantJSON: `{"a":1}`,
		},
		{
			name:     "inline_triple_backticks_before_json",
			input:    "Inline code ```x``` then {\"ok\": true}",
			wantJSON: `{"ok":true}`,
		},
		{
			name:     "prose_triple_backticks_before_json",
			input:    "Here is some text with ``` backticks in prose, and later: {\"ok\": true}",
			wantJSON: `{"ok":true}`,
		},
		{
			name:     "untagged_prose_fence_before_json",
			input:    "```\njust prose\n\n{\"ok\": true}",
			wantJSON: `{"ok":true}`,
		},
		{
			name:     "inline_code_before_bracket_and_fenced_json",
			input:    "Inline ```code here``` [see note]\n```\n{\"ok\": true}\n```",
			wantJSON: `{"ok":true}`,
		},
		{
			name:     "fallback_when_no_fence_or_container",
			input:    "just plain text",
			wantJSON: `"just plain text"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := opts.Repair(tc.input)
			if err != nil {
				t.Fatalf("ExtractJSON.Repair(%q) unexpected error: %v", tc.input, err)
			}
			if !json.Valid([]byte(got)) {
				t.Fatalf("ExtractJSON.Repair(%q) = %q is not valid JSON", tc.input, got)
			}

			var gotVal, wantVal any
			if err := json.Unmarshal([]byte(got), &gotVal); err != nil {
				t.Fatalf("unmarshal got %q failed: %v", got, err)
			}
			if err := json.Unmarshal([]byte(tc.wantJSON), &wantVal); err != nil {
				t.Fatalf("unmarshal want %q failed: %v", tc.wantJSON, err)
			}
			gotCanon, _ := json.Marshal(gotVal)
			wantCanon, _ := json.Marshal(wantVal)
			if !bytes.Equal(gotCanon, wantCanon) {
				t.Fatalf("ExtractJSON(%q)\n got: %s\nwant: %s", tc.input, gotCanon, wantCanon)
			}
		})
	}
}

func TestEscapeControlCharsOption(t *testing.T) {
	t.Parallel()

	escOpts := jsonmend.Options{EscapeControlChars: true}

	t.Run("default_rejects_raw_control_chars", func(t *testing.T) {
		t.Parallel()
		assertRepairError(t, jsonmend.Options{}, "\"abc\x00def\"", jsonmend.ErrInvalidCharacter, 4)
		assertRepairError(t, jsonmend.Options{}, "\"abc\x1fdef\"", jsonmend.ErrInvalidCharacter, 4)
		assertRepairError(t, jsonmend.Options{}, "foo\x01bar", jsonmend.ErrInvalidCharacter, 3)
		assertRepairError(t, jsonmend.Options{}, "/foo\x01/g", jsonmend.ErrInvalidCharacter, 4)
		assertRepairError(t, jsonmend.Options{}, "[\"a\" + \"b\x01\"]", jsonmend.ErrInvalidCharacter, 9)
		assertRepairError(t, jsonmend.Options{}, `["a" + "\uZZZZ"]`, jsonmend.ErrInvalidUnicode, 8)
		assertRepairError(t, jsonmend.Options{}, `"a" + "\uZZZZ"`, jsonmend.ErrInvalidUnicode, 7)
	})

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"nul", "\"abc\x00def\"", `"abc\u0000def"`},
		{"unit_sep", "\"abc\x1fdef\"", `"abc\u001fdef"`},
		{"soh_and_vt", "\"\x01\x0b\"", `"\u0001\u000b"`},
		{"standard_controls_still_short_escaped", "\"a\bb\fc\nd\re\tf\x00\"", `"a\bb\fc\nd\re\tf\u0000"`},
		{"in_object", "{\"k\":\"v\x07\"}", `{"k":"v\u0007"}`},
		{"unquoted_control_char", "foo\x01bar", `"foo\u0001bar"`},
		{"regex_control_char", "/foo\x01/g", `"/foo\u0001/g"`},
		{"concatenated_control_char", "[\"a\" + \"b\x01\"]", `["ab\u0001"]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertRepairWithOptions(t, escOpts, tc.input, tc.want)
		})
	}
}

func TestValidMatchesStdlib(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"spaces_only", "   \t\r\n  "},
		{"null", "null"},
		{"true", "true"},
		{"false", "false"},
		{"zero", "0"},
		{"neg_zero", "-0"},
		{"leading_zero", "01"},
		{"neg_leading_zero", "-01"},
		{"plus_num", "+1"},
		{"leading_dot", ".5"},
		{"trailing_dot", "1."},
		{"trailing_exp", "1e"},
		{"trailing_exp_sign", "1e+"},
		{"valid_float", "-123.456e-7"},
		{"valid_string", `"hello\n\t\"\\\/\b\f\r\u0041"`},
		{"invalid_escape", `"\a"`},
		{"short_unicode", `"\u123"`},
		{"bad_hex_unicode", `"\u123G"`},
		{"raw_newline_in_str", "\"a\nb\""},
		{"raw_nul_in_str", "\"a\x00b\""},
		{"raw_tab_in_str", "\"a\tb\""},
		{"del_char_valid", "\"a\x7fb\""},
		{"unclosed_str", `"abc`},
		{"valid_obj", `{"a":[1,true,false,null,{}],"b":"x"}`},
		{"trailing_comma_obj", `{"a":1,}`},
		{"trailing_comma_arr", `[1,]`},
		{"single_quotes", `{'a':1}`},
		{"trailing_garbage", `{} {}`},
		{"trailing_token", `true false`},
		{"missing_colon", `{"a" 1}`},
		{"non_string_key", `{1:2}`},
		{"unclosed_obj", `{"a":1`},
		{"unclosed_arr", `[1,2`},
		{"extra_close", `[1]]`},
		{"mismatched_close", `{"a":[1}]`},
		{"deep_nested_200", strings.Repeat("[", 200) + "1" + strings.Repeat("]", 200)},
		{"deep_nested_obj_200", strings.Repeat(`{"a":`, 200) + "1" + strings.Repeat("}", 200)},
		{"max_depth_exact", strings.Repeat("[", jsonmend.DefaultMaxDepth) + strings.Repeat("]", jsonmend.DefaultMaxDepth)},
		{"max_depth_exceeded", strings.Repeat("[", jsonmend.DefaultMaxDepth+1) + strings.Repeat("]", jsonmend.DefaultMaxDepth+1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := []byte(tc.input)
			got := jsonmend.Valid(src)
			want := json.Valid(src)
			if got != want {
				t.Fatalf("Valid(%q) = %v, want %v (encoding/json.Valid)", tc.input, got, want)
			}
		})
	}

	// RFC 3629 invalid UTF-8 byte sequences inside JSON strings must be rejected by Valid
	// and sanitized into valid UTF-8 RFC 8259 JSON by Repair.
	invalidUTF8 := []struct {
		name string
		src  []byte
	}{
		{"lone_ff", []byte("\"\xff\"")},
		{"lone_continuation", []byte("\"\x80\"")},
		{"truncated_2byte", []byte("\"\xc2\"")},
		{"overlong_2byte", []byte("\"\xc0\xaf\"")},
		{"truncated_3byte", []byte("\"\xe2\x82\"")},
		{"overlong_3byte_e0", []byte("\"\xe0\x80\xaf\"")},
		{"utf16_surrogate_ed", []byte("\"\xed\xa0\x80\"")},
		{"bad_3byte_cont", []byte("\"\xe2\x28\xa1\"")},
		{"truncated_4byte", []byte("\"\xf0\x9f\x98\"")},
		{"overlong_4byte_f0", []byte("\"\xf0\x80\x80\x80\"")},
		{"above_u10ffff_f4", []byte("\"\xf4\x90\x80\x80\"")},
		{"bad_4byte_cont", []byte("\"\xf1\x28\x80\x80\"")},
		{"valid_4byte_emoji_in_long_string", []byte(`"abcdefgh😀ijklmnop"`)},
		{"valid_2byte_3byte_4byte", []byte(`"é★😀"`)},
	}
	for _, tc := range invalidUTF8 {
		t.Run("utf8_"+tc.name, func(t *testing.T) {
			t.Parallel()
			isValidUTF8 := strings.HasPrefix(tc.name, "valid_")
			if got := jsonmend.Valid(tc.src); got != isValidUTF8 {
				t.Fatalf("Valid(%x) = %v, want %v", tc.src, got, isValidUTF8)
			}
			out, err := jsonmend.Repair(string(tc.src))
			if err != nil {
				t.Fatalf("Repair(%x) error: %v", tc.src, err)
			}
			if !jsonmend.Valid([]byte(out)) || !json.Valid([]byte(out)) {
				t.Fatalf("Repair(%x) = %x is not valid RFC 8259 UTF-8 JSON", tc.src, out)
			}
		})
	}
}

func TestSWARLaneBoundaries(t *testing.T) {
	t.Parallel()

	// Exercise all 8-byte SWAR lane alignments (offsets 0..15) for Valid and Repair.
	t.Run("valid_string_lanes", func(t *testing.T) {
		t.Parallel()

		tokens := []struct {
			name  string
			mid   string
			valid bool
		}{
			{"plain_ascii", "X", true},
			{"escaped_quote", `\"`, true},
			{"escaped_backslash", `\\`, true},
			{"escaped_newline", `\n`, true},
			{"valid_2byte_utf8", "ë", true},
			{"valid_3byte_utf8", "★", true},
			{"valid_4byte_utf8", "😀", true},
			{"del_0x7f", "\x7f", true},
			{"raw_nul", "\x00", false},
			{"raw_us_0x1f", "\x1f", false},
			{"raw_nl", "\n", false},
			{"bad_escape", `\a`, false},
			{"invalid_utf8_ff", "\xff", false},
			{"invalid_utf8_surrogate", "\xed\xa0\x80", false},
		}

		for _, tok := range tokens {
			for pad := range 16 {
				prefix := strings.Repeat("a", pad)
				suffix := strings.Repeat("b", 16-pad)
				src := []byte(`"` + prefix + tok.mid + suffix + `"`)
				got := jsonmend.Valid(src)
				if got != tok.valid {
					t.Fatalf("Valid(token=%s pad=%d) = %v, want %v (src=%q)", tok.name, pad, got, tok.valid, src)
				}
				if tok.valid && !json.Valid(src) {
					t.Fatalf("test bug: expected valid JSON for token=%s pad=%d", tok.name, pad)
				}
			}
		}
	})

	t.Run("single_quote_swar_lanes", func(t *testing.T) {
		t.Parallel()

		escOpts := jsonmend.Options{EscapeControlChars: true}
		tokens := []struct {
			name string
			mid  string
			want string
		}{
			{"plain", "X", "X"},
			{"double_quote", `"`, `\"`},
			{"escaped_single", `\'`, `'`},
			{"escaped_newline", `\n`, `\n`},
			{"raw_newline", "\n", `\n`},
			{"raw_tab", "\t", `\t`},
			{"utf8_2byte", "ë", "ë"},
			{"utf8_3byte", "★", "★"},
			{"utf8_4byte", "😀", "😀"},
			{"raw_nul_escaped", "\x00", `\u0000`},
		}

		for _, tok := range tokens {
			for pad := range 16 {
				prefix := strings.Repeat("a", pad)
				suffix := strings.Repeat("b", 16-pad)
				input := `{'k':'` + prefix + tok.mid + suffix + `'}`
				want := `{"k":"` + prefix + tok.want + suffix + `"}`
				assertRepairWithOptions(t, escOpts, input, want)
			}
		}
	})

	t.Run("closing_quote_delimiter_fast_paths", func(t *testing.T) {
		t.Parallel()

		assertRepair(t, `{"k":"0123456789","m":"abcdefghij"}`, `{"k":"0123456789","m":"abcdefghij"}`)
		assertRepair(t, `{'k':'0123456789','m':'abcdefghij'}`, `{"k":"0123456789","m":"abcdefghij"}`)
		assertRepair(t, `{"k":"0123456789" + "abcdefghij"}`, `{"k":"0123456789abcdefghij"}`)
		assertRepair(t, `{'k':'0123456789' + 'abcdefghij'}`, `{"k":"0123456789abcdefghij"}`)
		assertRepair(t, `{"k":"0123456789"/*c*/,"m":"abcdefghij"/*d*/}`, `{"k":"0123456789","m":"abcdefghij"}`)
		assertRepair(t, `["0123456789" , "abcdefghij"]`, `["0123456789" , "abcdefghij"]`)
		assertRepair(t, `["0123456789" + /*c*/ "abcdefghij"]`, `["0123456789abcdefghij"]`)
	})

	t.Run("valid_trailing_whitespace_and_truncation", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			input string
			want  bool
		}{
			{"  {\"a\": 1}  \n\t ", true},
			{"  [1, 2, 3]  \r\n ", true},
			{"  \"hello world\"  \n ", true},
			{"  {\"a\": 1  \n ", false},
			{"  [1, 2, 3  \n ", false},
			{"  \"hello world  \n ", false},
			{"  {\"a\": 1]  ", false},
			{"  [1, 2}  ", false},
			{"  true  \n", true},
			{"  false\t", true},
			{"  null ", true},
			{"  12345\n", true},
		}
		for _, tc := range cases {
			if got := jsonmend.Valid([]byte(tc.input)); got != tc.want {
				t.Fatalf("Valid(%q) = %v, want %v", tc.input, got, tc.want)
			}
		}
	})

	t.Run("options_valid_max_depth", func(t *testing.T) {
		t.Parallel()

		opts1 := jsonmend.Options{MaxDepth: 1}
		opts2 := jsonmend.Options{MaxDepth: 2}
		opts0 := jsonmend.Options{MaxDepth: 0}

		if !opts1.Valid([]byte(`{"a":1}`)) {
			t.Fatalf("Options{MaxDepth:1}.Valid({\"a\":1}) = false, want true")
		}
		if opts1.Valid([]byte(`{"a":{"b":1}}`)) {
			t.Fatalf("Options{MaxDepth:1}.Valid({\"a\":{\"b\":1}}) = true, want false")
		}
		if !opts2.Valid([]byte(`{"a":{"b":1}}`)) {
			t.Fatalf("Options{MaxDepth:2}.Valid({\"a\":{\"b\":1}}) = false, want true")
		}
		if opts2.Valid([]byte(`[[[1]]]`)) {
			t.Fatalf("Options{MaxDepth:2}.Valid([[[1]]]) = true, want false")
		}
		deepDefault := []byte(strings.Repeat("[", jsonmend.DefaultMaxDepth) + strings.Repeat("]", jsonmend.DefaultMaxDepth))
		if !opts0.Valid(deepDefault) {
			t.Fatalf("Options{MaxDepth:0}.Valid(depth=DefaultMaxDepth) = false, want true")
		}
	})

	t.Run("valid_string_parity_and_max_depth", func(t *testing.T) {
		t.Parallel()

		inputs := []string{
			"",
			"   ",
			`{"a":1,"b":"hello\nworld","c":[true,false,null,-12.34e+5]}`,
			`{"a":1,"b":"Cluster café 37.4 °C\n- status`,
			`{"a":1,}`,
			`{'a':1}`,
			`"abc` + "\xff" + `"`,
			`"abc` + "\x00" + `"`,
			`  [1, 2, 3]  ` + "\n",
		}
		for _, in := range inputs {
			got := jsonmend.ValidString(in)
			want := jsonmend.Valid([]byte(in))
			if got != want {
				t.Fatalf("ValidString(%q) = %v, want %v (Valid parity)", in, got, want)
			}
		}

		opts1 := jsonmend.Options{MaxDepth: 1}
		opts2 := jsonmend.Options{MaxDepth: 2}
		if !opts1.ValidString(`{"a":1}`) || opts1.ValidString(`{"a":{"b":1}}`) {
			t.Fatalf("Options{MaxDepth:1}.ValidString depth boundary mismatch")
		}
		if !opts2.ValidString(`{"a":{"b":1}}`) || opts2.ValidString(`[[[1]]]`) {
			t.Fatalf("Options{MaxDepth:2}.ValidString depth boundary mismatch")
		}
	})
}

func TestRepairBytesNonAliasing(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"valid_fast_path", `{"a":"hello","b":[1,2,3]}`, `{"a":"hello","b":[1,2,3]}`},
		{"repair_path", `{a:'hello',b:[1,2,3,]}`, `{"a":"hello","b":[1,2,3]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			src := []byte(tc.input)
			out, err := jsonmend.RepairBytes(src)
			if err != nil {
				t.Fatalf("RepairBytes(%q) error: %v", tc.input, err)
			}
			if string(out) != tc.want {
				t.Fatalf("RepairBytes(%q) = %q, want %q", tc.input, string(out), tc.want)
			}

			// Mutating src must not mutate out.
			for i := range src {
				src[i] = 'X'
			}
			if string(out) != tc.want {
				t.Fatalf("RepairBytes output aliased src: got %q after mutating src", string(out))
			}

			// Mutating out must not mutate a fresh src.
			src2 := []byte(tc.input)
			out2, err := jsonmend.RepairBytes(src2)
			if err != nil {
				t.Fatalf("RepairBytes(%q) second call error: %v", tc.input, err)
			}
			for i := range out2 {
				out2[i] = 'Y'
			}
			if string(src2) != tc.input {
				t.Fatalf("RepairBytes src mutated via output: got %q, want %q", string(src2), tc.input)
			}
		})
	}
}

func TestAppendRepairPrefixPreservation(t *testing.T) {
	t.Parallel()

	prefixes := [][]byte{
		[]byte("PREFIX:"),
		[]byte("  ,  \n"),
		[]byte(`{"existing": [1, 2], `),
	}

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"valid_fast_path", `{"k":"v"}`, `{"k":"v"}`, false},
		{"trailing_comma_strip", `{"a":1,}`, `{"a":1}`, false},
		{"root_trailing_comma_strip", `4,`, `4`, false},
		{"missing_comma_insert", "{\"a\":1\n\"b\":2}", "{\"a\":1,\n\"b\":2}", false},
		{"ndjson_wrap", "1\n2", "[\n1,\n2\n]", false},
		{"markdown_fence", "```json\n{\"a\":1}\n```", "\n{\"a\":1}\n", false},
		{"ellipsis_strip", `[1, 2, ...]`, `[1, 2 ]`, false},
		{"non_repairable_error", `{:2}`, "", true},
	}

	for _, prefix := range prefixes {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%q_%s", string(prefix), tc.name), func(t *testing.T) {
				t.Parallel()

				dst := make([]byte, len(prefix), len(prefix)+len(tc.input)+64)
				copy(dst, prefix)

				out, err := jsonmend.AppendRepair(dst, []byte(tc.input))
				if tc.wantErr {
					if err == nil {
						t.Fatalf("AppendRepair(%q, %q) expected error, got %q", prefix, tc.input, out)
					}
					if !bytes.Equal(dst[:len(prefix)], prefix) {
						t.Fatalf("prefix backing bytes corrupted on error: got %q, want %q", dst[:len(prefix)], prefix)
					}
					return
				}
				if err != nil {
					t.Fatalf("AppendRepair(%q, %q) unexpected error: %v", prefix, tc.input, err)
				}
				if !bytes.HasPrefix(out, prefix) {
					t.Fatalf("AppendRepair(%q, %q) lost prefix: got %q", prefix, tc.input, out)
				}
				tail := string(out[len(prefix):])
				if tail != tc.want {
					t.Fatalf("AppendRepair(%q, %q) tail = %q, want %q", prefix, tc.input, tail, tc.want)
				}
			})
		}
	}
}

// Allocation tests intentionally do NOT call t.Parallel() because testing.AllocsPerRun
// measures global runtime allocation statistics.
func TestZeroAllocContracts(t *testing.T) {
	validSmall := `{"a":2.3e100,"b":"str","c":null,"d":false,"e":[1,2,3]}`
	validBytes := []byte(validSmall)
	malformed := `{a: 'hello', b: [1, 2, 3,], flag: True}`
	malformedBytes := []byte(malformed)

	t.Run("Repair_valid_zero_allocs", func(t *testing.T) {
		allocs := testing.AllocsPerRun(100, func() {
			out, err := jsonmend.Repair(validSmall)
			if err != nil || out != validSmall {
				t.Fatalf("unexpected Repair result: %q, %v", out, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("Repair(valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("ExtractJSON_valid_zero_allocs", func(t *testing.T) {
		opts := jsonmend.Options{ExtractJSON: true}
		allocs := testing.AllocsPerRun(100, func() {
			out, err := opts.Repair(validSmall)
			if err != nil || out != validSmall {
				t.Fatalf("unexpected ExtractJSON.Repair result: %q, %v", out, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("ExtractJSON.Repair(valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("Valid_zero_allocs", func(t *testing.T) {
		allocs := testing.AllocsPerRun(100, func() {
			if !jsonmend.Valid(validBytes) {
				t.Fatalf("Valid(%q) = false, want true", validSmall)
			}
		})
		if allocs != 0 {
			t.Fatalf("Valid(valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("ValidString_zero_allocs", func(t *testing.T) {
		allocs := testing.AllocsPerRun(100, func() {
			if !jsonmend.ValidString(validSmall) {
				t.Fatalf("ValidString(%q) = false, want true", validSmall)
			}
		})
		if allocs != 0 {
			t.Fatalf("ValidString(valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("Options_ValidString_zero_allocs", func(t *testing.T) {
		opts := jsonmend.Options{MaxDepth: 16}
		allocs := testing.AllocsPerRun(100, func() {
			if !opts.ValidString(validSmall) {
				t.Fatalf("Options.ValidString(%q) = false, want true", validSmall)
			}
		})
		if allocs != 0 {
			t.Fatalf("Options.ValidString(valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("AppendRepair_valid_preallocated_zero_allocs", func(t *testing.T) {
		buf := make([]byte, 0, len(validBytes)+64)
		allocs := testing.AllocsPerRun(100, func() {
			out, err := jsonmend.AppendRepair(buf[:0], validBytes)
			if err != nil || len(out) != len(validBytes) {
				t.Fatalf("unexpected AppendRepair(valid) result: %q, %v", out, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("AppendRepair(prealloc, valid) allocs = %v, want 0", allocs)
		}
	})

	t.Run("AppendRepair_malformed_preallocated_zero_allocs", func(t *testing.T) {
		buf := make([]byte, 0, len(malformedBytes)*2+64)
		allocs := testing.AllocsPerRun(100, func() {
			out, err := jsonmend.AppendRepair(buf[:0], malformedBytes)
			if err != nil || len(out) == 0 {
				t.Fatalf("unexpected AppendRepair(malformed) result: %q, %v", out, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("AppendRepair(prealloc, malformed) allocs = %v, want 0", allocs)
		}
	})

	truncStream := `{"summary":"Service café-eu-west recovered after rolling restart.\nMetrics: p99 latency 14.2 ms.\nTemp 37.4 °C.","plan":"- Scale worker pool 20 nodes\n- Review soak in 3 days`
	truncStreamBytes := []byte(truncStream)

	t.Run("AppendRepair_truncated_stream_preallocated_zero_allocs", func(t *testing.T) {
		buf := make([]byte, 0, len(truncStreamBytes)+64)
		allocs := testing.AllocsPerRun(100, func() {
			out, err := jsonmend.AppendRepair(buf[:0], truncStreamBytes)
			if err != nil || len(out) != len(truncStreamBytes)+2 {
				t.Fatalf("unexpected AppendRepair(truncated) result: %q, %v", out, err)
			}
		})
		if allocs != 0 {
			t.Fatalf("AppendRepair(prealloc, truncated) allocs = %v, want 0", allocs)
		}
	})

	t.Run("Repair_truncated_stream_single_alloc", func(t *testing.T) {
		allocs := testing.AllocsPerRun(100, func() {
			out, err := jsonmend.Repair(truncStream)
			if err != nil || len(out) != len(truncStream)+2 {
				t.Fatalf("unexpected Repair(truncated) result: %q, %v", out, err)
			}
		})
		if allocs != 1 {
			t.Fatalf("Repair(truncated) allocs = %v, want 1", allocs)
		}
	})
}

func TestSIMDLaneBoundariesAndTruncatedFastPath(t *testing.T) {
	t.Parallel()

	t.Run("simd_32byte_lane_boundaries_double_and_single", func(t *testing.T) {
		t.Parallel()

		doubleTokens := []struct {
			name  string
			mid   string
			valid bool
		}{
			{"plain_ascii", "X", true},
			{"escaped_quote", `\"`, true},
			{"escaped_backslash", `\\`, true},
			{"escaped_newline", `\n`, true},
			{"escaped_unicode", `\u0041`, true},
			{"valid_2byte_utf8", "ë", true},
			{"valid_3byte_utf8", "★", true},
			{"valid_4byte_utf8", "😀", true},
			{"consecutive_2byte_utf8", "ëïéöü°", true},
			{"consecutive_3byte_utf8", "日本語テスト", true},
			{"double_escape_same_chunk", `\n\"\\`, true},
			{"del_0x7f", "\x7f", true},
			{"raw_nul", "\x00", false},
			{"raw_us_0x1f", "\x1f", false},
			{"bad_escape", `\a`, false},
			{"bad_unicode", `\u123G`, false},
			{"invalid_utf8_ff", "\xff", false},
			{"invalid_utf8_surrogate", "\xed\xa0\x80", false},
		}

		for _, tok := range doubleTokens {
			for pad := range 40 {
				prefix := strings.Repeat("a", pad)
				suffix := strings.Repeat("b", 40-pad)
				src := []byte(`{"k":"` + prefix + tok.mid + suffix + `"}`)
				got := jsonmend.Valid(src)
				if got != tok.valid {
					t.Fatalf("Valid(token=%s pad=%d) = %v, want %v", tok.name, pad, got, tok.valid)
				}
				if tok.valid {
					out, err := jsonmend.Repair(string(src))
					if err != nil || out != string(src) {
						t.Fatalf("Repair(valid token=%s pad=%d) = (%q, %v)", tok.name, pad, out, err)
					}
					// Truncated mid-string across all 32-byte SIMD lane offsets
					trunc := string(src[:len(src)-2])
					outT, errT := jsonmend.Repair(trunc)
					if errT != nil || outT != string(src) {
						t.Fatalf("Repair(trunc token=%s pad=%d) = (%q, %v), want %q", tok.name, pad, outT, errT, string(src))
					}
				}
			}
		}

		// Single-quoted SIMD lane boundaries (0..39)
		escOpts := jsonmend.Options{EscapeControlChars: true}
		singleTokens := []struct {
			name string
			mid  string
			want string
		}{
			{"escaped_newline", `\n`, `\n`},
			{"double_escape", `\n\t\\`, `\n\t\\`},
			{"utf8_2byte", "ë", "ë"},
			{"utf8_3byte", "★", "★"},
			{"utf8_4byte", "😀", "😀"},
			{"double_quote", `"`, `\"`},
			{"escaped_single", `\'`, `'`},
			{"raw_nul", "\x00", `\u0000`},
		}
		for _, tok := range singleTokens {
			for pad := range 40 {
				prefix := strings.Repeat("a", pad)
				suffix := strings.Repeat("b", 40-pad)
				input := `{'k':'` + prefix + tok.mid + suffix + `'}`
				want := `{"k":"` + prefix + tok.want + suffix + `"}`
				assertRepairWithOptions(t, escOpts, input, want)
			}
		}
	})

	t.Run("truncated_fast_path_all_eof_states", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name  string
			input string
			want  string
		}{
			{"open_obj_ws", "{   ", "{}   "},
			{"open_arr_ws", "[  \n", "[]  \n"},
			{"nested_open_obj_ws", `{"a": { ` + "\n", `{"a": {}} ` + "\n"},
			{"value_str_trailing_ws", `{"a": "hello  `, `{"a": "hello"}  `},
			{"value_str_only_ws", `{"a": "   `, `{"a": ""}   `},
			{"value_str_escaped_quote_eof", `{"a": "hello\"`, `{"a": "hello\""}`},
			{"value_str_escaped_bs_eof", `{"a": "hello\\`, `{"a": "hello\\"}`},
			{"value_str_triple_bs_eof", `{"a": "hello\\\`, `{"a": "hello\\"}`},
			{"value_str_lone_bs_ws_eof", `{"a": "hello  \`, `{"a": "hello"}  `},
			{"value_str_incomplete_u_ws_eof", `{"a": "hello \u20`, `{"a": "hello"} `},
			{"value_str_bracket_fallback", `["hello]`, `["hello"]`},
			{"value_str_brace_fallback", `{"a":"hello}`, `{"a":"hello"}`},
			{"value_str_plus_fallback", `{"a":"hello +`, `{"a":"hello"}`},
			{"complete_key_ws_eof", `{"foo" `, `{"foo": null}`},
			{"complete_key_nl_eof", "{\"foo\"\n  ", "{\"foo\":\n  null}"},
			{"unclosed_key_ws_eof", `{"foo  `, `{"foo":  null}`},
			{"unclosed_key_bs_eof", `{"foo\`, `{"foo":null}`},
			{"unclosed_key_unicode_ws_eof", `{"s \ud`, `{"s": null}`},
			{"after_colon_space_eof", `{"a": `, `{"a": null}`},
			{"after_colon_nl_eof", "{\"a\":\n  ", "{\"a\":\n  null}"},
			{"trailing_comma_obj_nl", "{\n  \"a\": 1,\n  ", "{\n  \"a\": 1}\n  "},
			{"trailing_comma_arr_nl", "[\n  1,\n  ", "[\n  1]\n  "},
			{"trailing_comma_ws_before", "{\n  \"a\": 1\n  ,\n  ", "{\n  \"a\": 1}\n\n  "},
			{"num_minus_eof", `{"x": -`, `{"x": -0}`},
			{"num_dot_eof", `{"x": 2.`, `{"x": 2.0}`},
			{"num_zero_dot_eof", `{"x": 0.`, `{"x": 0.0}`},
			{"num_neg_zero_dot_eof", `{"x": -0.`, `{"x": -0.0}`},
			{"num_exp_eof", `{"x": 2e`, `{"x": 2e0}`},
			{"num_exp_plus_eof", `{"x": 2.5e+`, `{"x": 2.5e+0}`},
			{"num_exp_minus_eof", `{"x": 2.5e-`, `{"x": 2.5e-0}`},
			{"num_zero_exp_eof", `{"x": 0e`, `{"x": 0e0}`},
			{"num_leading_zero_dot_fallback", `{"x": 00.`, `{"x": "00."}`},
			{"num_leading_zero_exp_fallback", `{"x": 05e`, `{"x": "05e"}`},
			{"ws_multi_newlines_spaces", "[\n\n" + strings.Repeat(" ", 40) + "1,\n\t\r\n" + strings.Repeat(" ", 33) + "2\n\n]", "[\n\n" + strings.Repeat(" ", 40) + "1,\n\t\r\n" + strings.Repeat(" ", 33) + "2\n\n]"},
			{"long_frac_digits_valid", `[-65.613616999999977,43.420273000000009,0.1234567,0.12345678,0.123456789]`, `[-65.613616999999977,43.420273000000009,0.1234567,0.12345678,0.123456789]`},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				assertRepair(t, tc.input, tc.want)
			})
		}
	})

	t.Run("simd_64byte_two_stage_boundaries_and_ndjson", func(t *testing.T) {
		t.Parallel()

		// Sweep straddling tokens across all 64-byte block boundaries (offsets 0..79).
		scalarTokens := []struct {
			raw   string
			valid bool
		}{
			{"-65.613616999999977", true},
			{"-0.123456789012345", true},
			{"-5.25", true},
			{"1234567890.5e+12", true},
			{"0", true},
			{"-0", true},
			{"true", true},
			{"false", true},
			{"null", true},
			{`"plain\n\"\\\u00e9ë★😀"`, true},
			{"01", false},
			{"-01", false},
			{"1.", false},
			{"1e+", false},
		}

		for _, tok := range scalarTokens {
			for pad := range 80 {
				ws := strings.Repeat(" ", pad)
				tail := strings.Repeat(" ", 80-pad)
				src := []byte("[" + ws + tok.raw + "," + tok.raw + tail + "]")
				if got := jsonmend.Valid(src); got != tok.valid {
					t.Fatalf("Valid(64B tok=%s pad=%d) = %v, want %v", tok.raw, pad, got, tok.valid)
				}
				if tok.valid {
					s := string(src)
					out, err := jsonmend.Repair(s)
					if err != nil || out != s {
						t.Fatalf("Repair(64B valid tok=%s pad=%d) = (%q, %v)", tok.raw, pad, out, err)
					}
					// Also test >=64B truncated EOF states across offsets
					trunc := s[:len(s)-1]
					outT, errT := jsonmend.Repair(trunc)
					if errT != nil || !json.Valid([]byte(outT)) {
						t.Fatalf("Repair(64B trunc tok=%s pad=%d) = (%q, %v)", tok.raw, pad, outT, errT)
					}
				}
			}
		}

		// Bitset container stack boundaries at depths 63, 64, 65, 127, 128, 129, 200 (closed & truncated).
		for _, d := range []int{63, 64, 65, 127, 128, 129, 200} {
			var openB, closeB strings.Builder
			for level := range d {
				if level%2 == 0 {
					openB.WriteString(`{"k":`)
					closeB.WriteByte('}')
				} else {
					openB.WriteByte('[')
					closeB.WriteByte(']')
				}
			}
			// Reverse closers
			cls := []byte(closeB.String())
			for l, r := 0, len(cls)-1; l < r; l, r = l+1, r-1 {
				cls[l], cls[r] = cls[r], cls[l]
			}
			validDoc := openB.String() + "1" + string(cls)
			if !jsonmend.ValidString(validDoc) {
				t.Fatalf("ValidString(depth=%d) = false, want true", d)
			}
			assertRepair(t, openB.String()+"1", validDoc)
		}

		// Fast-path valid NDJSON > 1024 lines (tests stack chunk overflow loop + AppendRepair 0-alloc).
		var ndIn, ndWant strings.Builder
		ndWant.WriteString("[\n")
		const lines = 1100
		for i := range lines {
			if i > 0 {
				ndIn.WriteByte('\n')
				ndWant.WriteString(",\n")
			}
			line := `{"seq":123,"ok":true,"msg":"regel met ë en ★"}`
			ndIn.WriteString(line)
			ndWant.WriteString(line)
		}
		ndWant.WriteString("\n]")
		assertRepair(t, ndIn.String(), ndWant.String())
	})
}
