package jsonmend_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fgn/jsonmend"
)

func TestKeiserLemireUTF8AndEscapeBoundaries(t *testing.T) {
	t.Parallel()

	padPrefix := func(n int) string {
		return strings.Repeat("a", n)
	}

	validSeqs := [][]byte{
		[]byte("ëïé"),                              // 2-byte Latin-1 supplement
		[]byte("\xc2\x80\xdf\xbf"),                 // min/max 2-byte UTF-8
		[]byte("\xe0\xa0\x80\xed\x9f\xbf"),         // 3-byte boundaries before surrogates
		[]byte("\xee\x80\x80\xef\xbf\xbf"),         // 3-byte boundaries after surrogates
		[]byte("\xf0\x90\x80\x80\xf4\x8f\xbf\xbf"), // min/max 4-byte UTF-8
		[]byte(`\n\"\\\/\b\f\r\t\u0041\uD83D\uDE00`),
		[]byte(strings.Repeat(`\`, 127) + `"`),
		[]byte(strings.Repeat(`\`, 128) + `n`),
	}

	offsets := []int{0, 1, 28, 29, 30, 31, 32, 33, 60, 61, 62, 63, 64, 65, 95, 96, 126, 127, 128, 129}
	for si, seq := range validSeqs {
		for _, off := range offsets {
			doc := make([]byte, 0, off+len(seq)+64)
			doc = append(doc, `{"k":"`...)
			doc = append(doc, padPrefix(off)...)
			doc = append(doc, seq...)
			doc = append(doc, `","tail":1}`...)
			if !json.Valid(doc) {
				t.Fatalf("test bug: seq %d off %d not valid encoding/json", si, off)
			}
			if !jsonmend.Valid(doc) {
				t.Fatalf("Valid rejected valid UTF-8/escape seq %d at offset %d", si, off)
			}
			if !jsonmend.ValidString(string(doc)) {
				t.Fatalf("ValidString rejected valid UTF-8/escape seq %d at offset %d", si, off)
			}
			rep, err := jsonmend.RepairBytes(doc)
			if err != nil || !bytes.Equal(rep, doc) {
				t.Fatalf("RepairBytes altered/failed valid UTF-8/escape seq %d at offset %d: err=%v", si, off, err)
			}
		}
	}

	invalidPayloads := []struct {
		name string
		raw  []byte
	}{
		{"overlong_2b_c0", []byte("\xc0\x80")},
		{"overlong_2b_c1", []byte("\xc1\xbf")},
		{"lone_cont_80", []byte("\x80")},
		{"lone_cont_bf", []byte("\xbf")},
		{"overlong_3b_e0", []byte("\xe0\x9f\xbf")},
		{"surrogate_ed_a0", []byte("\xed\xa0\x80")},
		{"surrogate_ed_bf", []byte("\xed\xbf\xbf")},
		{"overlong_4b_f0", []byte("\xf0\x8f\xbf\xbf")},
		{"gt_10ffff_f4", []byte("\xf4\x90\x80\x80")},
		{"invalid_lead_f5", []byte("\xf5\x80\x80\x80")},
		{"trunc_2b_before_quote", []byte("\xc3")},
		{"trunc_3b_before_quote", []byte("\xe2\x82")},
		{"trunc_4b_before_quote", []byte("\xf0\x9f\x98")},
		{"double_lead", []byte("\xc3\xc3\xab")},
		{"ctrl_00", []byte{0x00}},
		{"ctrl_0a", []byte{'\n'}},
		{"ctrl_1f", []byte{0x1f}},
		{"bad_esc_x", []byte(`\x41`)},
		{"bad_esc_utf8", []byte("\\\xc3\xab")},
		{"bad_uhex_3", []byte(`\u123`)},
		{"bad_uhex_g", []byte(`\u123g`)},
		{"even_bs_esc_ctrl", append([]byte(strings.Repeat(`\`, 64)), '\n')},
	}

	for _, tc := range invalidPayloads {
		for _, off := range offsets {
			doc := make([]byte, 0, off+len(tc.raw)+64)
			doc = append(doc, `{"k":"`...)
			doc = append(doc, padPrefix(off)...)
			doc = append(doc, tc.raw...)
			doc = append(doc, `"}`...)
			if jsonmend.Valid(doc) {
				t.Fatalf("Valid accepted invalid %s at offset %d", tc.name, off)
			}
			if jsonmend.ValidString(string(doc)) {
				t.Fatalf("ValidString accepted invalid %s at offset %d", tc.name, off)
			}
		}
	}

	for _, off := range []int{54, 55, 56, 57, 58, 59, 60, 61, 62, 63} {
		for _, escTail := range []string{`\`, `\u`, `\u1`, `\u12`, `\u123`} {
			doc := []byte(`{"note":"` + padPrefix(off) + escTail)
			rep, err := jsonmend.RepairBytes(doc)
			if err != nil || !json.Valid(rep) {
				t.Fatalf("RepairBytes failed on truncated escape %q at off %d: rep=%q err=%v", escTail, off, rep, err)
			}
		}
	}
}

func TestNumberArrayAutomatonAdversarial(t *testing.T) {
	t.Parallel()

	baseNums := strings.Repeat("-65.613616999999977,43.420273000000009,", 6)
	validDocs := []string{
		`[[` + baseNums + `1e-05,1E+05,0,0.0,-0.0]]`,
		`[ ` + baseNums + "0.125,\n\t1e+10,\r\n-0 ]",
		`[[[],[-0,0,1.5],[` + baseNums + `1]]]`,
		strings.Repeat("[", 70) + `1,2,3` + strings.Repeat("]", 69) + strings.Repeat(",1", 40) + `]`,
		strings.Repeat("[", 135) + `-1.25e-09` + strings.Repeat("]", 135),
	}
	for idx, s := range validDocs {
		b := []byte(s)
		if !json.Valid(b) {
			t.Fatalf("test bug: validDoc[%d] failed encoding/json", idx)
		}
		if !jsonmend.Valid(b) {
			t.Fatalf("Valid rejected validDoc[%d]", idx)
		}
		rep, err := jsonmend.RepairBytes(b)
		if err != nil || !bytes.Equal(rep, b) {
			t.Fatalf("RepairBytes failed/modified validDoc[%d]: err=%v", idx, err)
		}
	}

	padFloats := strings.Repeat("12.34,", 10)
	invalidDocs := []struct {
		name string
		src  string
	}{
		{"lead_zero_01_fast", `[` + padFloats + `01,2]`},
		{"lead_zero_neg_05_fast", `[` + padFloats + `-05,2]`},
		{"double_dot_across_boundary", `[` + strings.Repeat("1", 58) + `.2.3,4]`},
		{"dot_after_exp_across_rare", `[` + padFloats + `1e2.3,4]`},
		{"dot_after_exp_split", `[` + strings.Repeat("1", 59) + `e2` + strings.Repeat("0", 64) + `.3]`},
		{"ws_between_nums", `[` + padFloats + `123   456]`},
		{"trailing_comma", `[` + padFloats + `1,]`},
		{"extra_rbr", `[[` + padFloats + `1]]]`},
		{"unclosed_lbr", `[[` + padFloats + `1]`},
		{"plus_without_exp", `[` + padFloats + `+1]`},
		{"minus_mid_num", `[` + padFloats + `1-2]`},
		{"empty_dot", `[` + padFloats + `.5]`},
		{"trailing_dot", `[` + padFloats + `1.]`},
		{"trailing_exp", `[` + padFloats + `1e]`},
		{"missing_comma_arr", `[` + padFloats + `1[2]]`},
		{"after_arr_digit", `[[` + padFloats + `1]2]`},
		{"invalid_char_a", `[` + padFloats + `1a]`},
	}
	for _, tc := range invalidDocs {
		b := []byte(tc.src)
		if json.Valid(b) {
			t.Fatalf("test bug: %s unexpectedly valid in encoding/json", tc.name)
		}
		if jsonmend.Valid(b) {
			t.Fatalf("Valid accepted invalid number array %s: %s", tc.name, tc.src)
		}
	}

	deep := strings.Repeat("[", 10) + padFloats + "1" + strings.Repeat("]", 10)
	if !(jsonmend.Options{MaxDepth: 10}).Valid([]byte(deep)) {
		t.Fatalf("Options{MaxDepth: 10}.Valid rejected depth-10 number array")
	}
	if (jsonmend.Options{MaxDepth: 9}).Valid([]byte(deep)) {
		t.Fatalf("Options{MaxDepth: 9}.Valid accepted depth-10 number array")
	}

	dropAcross := `[[[` + strings.Repeat("1.5,", 15) + `1]],[[2.5,` + strings.Repeat("3.5,", 15) + `4]]]`
	if !json.Valid([]byte(dropAcross)) || !jsonmend.Valid([]byte(dropAcross)) {
		t.Fatalf("Valid failed on depth-dropping multi-block array")
	}

	for pad := 58; pad <= 70; pad++ {
		prefix := `[` + strings.Repeat("1,", pad/2)
		for _, tail := range []string{"-", "1.", "1e", "1e+", "1e-", "0", " ", ","} {
			in := []byte(prefix + tail)
			rep, err := jsonmend.RepairBytes(in)
			if err != nil || !json.Valid(rep) {
				t.Fatalf("RepairBytes failed on truncated numeric array pad=%d tail=%q: rep=%q err=%v", pad, tail, rep, err)
			}
			app, err := jsonmend.AppendRepair(nil, in)
			if err != nil || !bytes.Equal(app, rep) {
				t.Fatalf("AppendRepair mismatch pad=%d tail=%q: app=%q rep=%q err=%v", pad, tail, app, rep, err)
			}
		}
	}
}

func TestBulkPrefixResumeAndSWAREdgeCases(t *testing.T) {
	t.Parallel()

	// Bulk-prefix resume across all 3 resume modes (after ':', at ',', after '{'/'[') at >= 512B.
	validPrefix := `{"header":"` + strings.Repeat("x", 600) + `","items":[` + strings.Repeat(`{"id":1,"ok":true},`, 20)
	cases := []struct {
		name string
		in   string
	}{
		{"resume_after_colon_unquoted", validPrefix + `{"id":2,"name": Weiss Savage}]}`},
		{"resume_at_comma_unquoted_key", validPrefix + `{"id":2, unquoted_key: "val"}]}`},
		{"resume_after_open_brace", validPrefix + `{unquoted_first: 123, "b": True}]}`},
		{"resume_after_open_brack", `{"pad":"` + strings.Repeat("y", 600) + `","arr":[True, False, None, 'tail',]}`},
		{"resume_in_long_string_newline", validPrefix + `{"id":3,"bio":"line1` + "\n" + `line2"}]}`},
	}
	for _, tc := range cases {
		gotStr, err := jsonmend.Repair(tc.in)
		if err != nil || !json.Valid([]byte(gotStr)) {
			t.Fatalf("%s: Repair failed: err=%v out=%q", tc.name, err, gotStr)
		}
		gotBytes, err := jsonmend.AppendRepair(nil, []byte(tc.in))
		if err != nil || string(gotBytes) != gotStr {
			t.Fatalf("%s: AppendRepair != Repair: err=%v", tc.name, err)
		}
		// Compare against short-prefix version (< 512B, which forces full parseRoot without bulk resume!)
		shortIn := strings.Replace(tc.in, strings.Repeat("x", 600), "x", 1)
		shortIn = strings.Replace(shortIn, strings.Repeat("y", 600), "y", 1)
		shortIn = strings.Replace(shortIn, strings.Repeat(`{"id":1,"ok":true},`, 20), `{"id":1,"ok":true},`, 1)
		wantShort, err := jsonmend.Repair(shortIn)
		if err != nil {
			t.Fatalf("%s: short reference failed: %v", tc.name, err)
		}
		gotComparable := strings.Replace(gotStr, strings.Repeat("x", 600), "x", 1)
		gotComparable = strings.Replace(gotComparable, strings.Repeat("y", 600), "y", 1)
		gotComparable = strings.Replace(gotComparable, strings.Repeat(`{"id":1,"ok":true},`, 20), `{"id":1,"ok":true},`, 1)
		if gotComparable != wantShort {
			t.Fatalf("%s: bulk resume output diverged from full parser:\ngot:  %s\nwant: %s", tc.name, gotComparable, wantShort)
		}
	}

	// SWAR borrow false-positive patterns and 6-byte CJK runs.
	for _, pat := range []string{`\"#`, `\\]`, `\\\\]]`, `\"\"##`, `\\]\n\"#`} {
		for pad := range 36 {
			s := `{"k":"` + strings.Repeat("a", pad) + pat + strings.Repeat("z", 36-pad) + `"}`
			if !jsonmend.Valid([]byte(s)) {
				t.Fatalf("Valid(%q) = false, want true", s)
			}
			got, err := jsonmend.Repair(s)
			if err != nil || got != s {
				t.Fatalf("Repair(%q) = (%q, %v), want exact identity", s, got, err)
			}
		}
	}
	cjk := "名前前田あゆみ第一印象なんか日本語テスト"
	for nRunes := 1; nRunes <= 12; nRunes++ {
		sub := string([]rune(cjk)[:nRunes])
		for pad := range 20 {
			s := `{"t":"` + strings.Repeat("x", pad) + sub + `\n` + sub + `"}`
			if !jsonmend.Valid([]byte(s)) {
				t.Fatalf("Valid(cjk nRunes=%d pad=%d) = false", nRunes, pad)
			}
			got, err := jsonmend.Repair(s)
			if err != nil || got != s {
				t.Fatalf("Repair(cjk) = (%q, %v)", got, err)
			}
		}
	}
}
