package bench_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fgn/jsonmend"
	"github.com/kaptinlin/jsonrepair"
)

func marshalJSONStringNoEscape(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func TestKnownBugsHeadToHead(t *testing.T) {
	type bugCase struct {
		name  string
		input string
		opts  jsonmend.Options
		check func(out string) (bool, string)
	}

	checkMapField := func(key, want string) func(string) (bool, string) {
		return func(out string) (bool, string) {
			var m map[string]any
			if err := json.Unmarshal([]byte(out), &m); err != nil {
				return false, "unmarshal failed: " + err.Error()
			}
			got, ok := m[key]
			if !ok {
				return false, "missing key " + key
			}
			gotStr, ok := got.(string)
			if !ok {
				return false, "non-string value for " + key
			}
			if gotStr != want {
				return false, "got " + marshalJSONStringNoEscape(gotStr) + ", want " + marshalJSONStringNoEscape(want)
			}
			return true, ""
		}
	}

	cases := []bugCase{
		{
			name:  "array_comma_inside_string",
			input: `["hello,"]`,
			check: func(out string) (bool, string) {
				var arr []string
				if err := json.Unmarshal([]byte(out), &arr); err != nil {
					return false, "unmarshal failed: " + err.Error()
				}
				if len(arr) != 1 || arr[0] != "hello," {
					return false, "got " + out + `, want ["hello,"]`
				}
				return true, ""
			},
		},
		{
			name:  "newline_and_path_words_valid",
			input: `{"notes": "10 req/s\n- Recent deploy\n- History ok"}`,
			check: checkMapField("notes", "10 req/s\n- Recent deploy\n- History ok"),
		},
		{
			name:  "newline_and_path_words_truncated",
			input: `{"notes": "10 req/s\n- Recent deploy\n- History ok", "next": "Review`,
			check: checkMapField("notes", "10 req/s\n- Recent deploy\n- History ok"),
		},
		{
			name:  "three_segment_newline_list_truncated",
			input: `{"changelog":"alpha\nbeta\ngamma","next":"a`,
			check: checkMapField("changelog", "alpha\nbeta\ngamma"),
		},
		{
			name:  "colon_before_newline_truncated",
			input: `{"sections":"Build:\n\nTest:\n\nDeploy:\n\nVerify:","next":"a`,
			check: checkMapField("sections", "Build:\n\nTest:\n\nDeploy:\n\nVerify:"),
		},
		{
			name:  "period_before_newline_truncated",
			input: `{"summary":"Done.\n","next":"a`,
			check: checkMapField("summary", "Done.\n"),
		},
		{
			name:  "recent_keyword_after_newline_truncated",
			input: `{"history":"Baseline.\nPool cap recent bump.","next":"a`,
			check: checkMapField("history", "Baseline.\nPool cap recent bump."),
		},
		{
			name:  "unquoted_url_with_single_quote",
			input: `{url: https://example.com/user's-profile}`,
			check: checkMapField("url", "https://example.com/user's-profile"),
		},
		{
			name:  "unquoted_string_with_backslash",
			input: `{raw: foo\xbar}`,
			check: checkMapField("raw", `foo\xbar`),
		},
		{
			name:  "unquoted_string_with_raw_tab",
			input: "{raw: foo\tbar}",
			check: checkMapField("raw", "foo\tbar"),
		},
		{
			name:  "llm_prose_wrapping_fenced_json",
			input: "Here is the summary report:\n\n```json\n{\"status\": \"ok\", \"plan\": \"Deploy\\nVerify\",}\n```\n\nLet me know if you need adjustments.",
			opts:  jsonmend.Options{ExtractJSON: true},
			check: checkMapField("plan", "Deploy\nVerify"),
		},
		{
			name:  "llm_prose_wrapping_bare_json",
			input: `Sure! Here is the extracted payload: {"owner": "Ada", "active": True,} Hope this helps!`,
			opts:  jsonmend.Options{ExtractJSON: true},
			check: checkMapField("owner", "Ada"),
		},
	}

	var jmPass, kpPass int
	for _, tc := range cases {
		jmOut, jmErr := tc.opts.Repair(tc.input)
		jmStatus := "PASS"
		if jmErr != nil {
			jmStatus = "ERROR: " + jmErr.Error()
			t.Errorf("[%s] jsonmend error: %v", tc.name, jmErr)
		} else if !json.Valid([]byte(jmOut)) {
			jmStatus = "INVALID_JSON: " + jmOut
			t.Errorf("[%s] jsonmend produced invalid JSON: %s", tc.name, jmOut)
		} else if ok, reason := tc.check(jmOut); !ok {
			jmStatus = "WRONG: " + reason
			t.Errorf("[%s] jsonmend semantic mismatch: %s (out=%s)", tc.name, reason, jmOut)
		} else {
			jmPass++
		}

		kpOut, kpErr := jsonrepair.Repair(tc.input)
		kpStatus := "PASS"
		if kpErr != nil {
			kpStatus = "ERROR (" + kpErr.Error() + ")"
		} else if !json.Valid([]byte(kpOut)) {
			kpStatus = "INVALID_JSON (" + kpOut + ")"
		} else if ok, reason := tc.check(kpOut); !ok {
			kpStatus = "CORRUPTED (" + reason + ")"
		} else {
			kpPass++
		}

		t.Logf("  %-40s | jsonmend=%-4s | kaptinlin=%s", tc.name, jmStatus, kpStatus)
	}
	t.Logf("Known-bugs head-to-head summary: jsonmend=%d/%d, kaptinlin=%d/%d", jmPass, len(cases), kpPass, len(cases))
}
