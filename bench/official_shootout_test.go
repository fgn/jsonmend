package bench_test

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	realalex "github.com/RealAlexandreAI/json-repair"
	"github.com/fgn/jsonmend"
	kaptinlin "github.com/kaptinlin/jsonrepair"
)

type officialLib struct {
	name string
	fn   func(string) (string, error)
}

func officialCallSafe(fn func(string) (string, error), in string) (out string, panicked bool, recoveredPanic bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			out = ""
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	out, err = fn(in)
	if err != nil && strings.Contains(err.Error(), "panic:") {
		recoveredPanic = true
	}
	return out, false, recoveredPanic, err
}

func officialDecodeJSON(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func officialJSONSemanticallyEqual(a, b string) bool {
	if !json.Valid([]byte(a)) || !json.Valid([]byte(b)) {
		return false
	}
	if a == b {
		return true
	}
	va, err := officialDecodeJSON(a)
	if err != nil {
		return false
	}
	vb, err := officialDecodeJSON(b)
	if err != nil {
		return false
	}
	return officialJSONValuesEqual(va, vb)
}

func officialJSONValuesEqual(a, b any) bool {
	switch va := a.(type) {
	case nil:
		return b == nil
	case bool:
		vb, ok := b.(bool)
		return ok && va == vb
	case string:
		vb, ok := b.(string)
		return ok && va == vb
	case json.Number:
		vb, ok := b.(json.Number)
		return ok && officialJSONNumbersEqual(va, vb)
	case []any:
		vb, ok := b.([]any)
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if !officialJSONValuesEqual(va[i], vb[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		vb, ok := b.(map[string]any)
		if !ok || len(va) != len(vb) {
			return false
		}
		for k, av := range va {
			bv, exists := vb[k]
			if !exists || !officialJSONValuesEqual(av, bv) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func officialSmallExponent(numStr string) bool {
	idx := strings.IndexAny(numStr, "eE")
	if idx < 0 {
		return true
	}
	exp, err := strconv.Atoi(numStr[idx+1:])
	if err != nil {
		return false
	}
	return exp >= -1000 && exp <= 1000
}

func officialJSONNumbersEqual(a, b json.Number) bool {
	sa, sb := string(a), string(b)
	if sa == sb {
		return true
	}
	if officialSmallExponent(sa) && officialSmallExponent(sb) {
		ra, okA := new(big.Rat).SetString(sa)
		rb, okB := new(big.Rat).SetString(sb)
		if okA && okB {
			return ra.Cmp(rb) == 0
		}
	}
	fa, _, errA := big.ParseFloat(sa, 10, 256, big.ToNearestEven)
	fb, _, errB := big.ParseFloat(sb, 10, 256, big.ToNearestEven)
	if errA == nil && errB == nil {
		return fa.Cmp(fb) == 0
	}
	return false
}

func TestOfficialSuitesThreeWayShootout(t *testing.T) {
	libs := []officialLib{
		{name: "jsonmend", fn: jsonmend.Repair},
		{name: "kaptinlin v0.4.10", fn: kaptinlin.Repair},
		{name: "RealAlexandreAI v0.0.19", fn: realalex.RepairJSON},
	}

	t.Run("JSONTestSuite", func(t *testing.T) {
		runJSONTestSuiteShootout(t, libs)
	})

	t.Run("JosDeJong", func(t *testing.T) {
		runJosDeJongShootout(t, libs)
	})

	t.Run("Mangiucugna", func(t *testing.T) {
		libsWithExtract := []officialLib{
			{name: "jsonmend (default)", fn: jsonmend.Repair},
			{name: "jsonmend (ExtractJSON)", fn: jsonmend.Options{ExtractJSON: true}.Repair},
			{name: "kaptinlin v0.4.10", fn: kaptinlin.Repair},
			{name: "RealAlexandreAI v0.0.19", fn: realalex.RepairJSON},
		}
		runMangiucugnaShootout(t, libsWithExtract)
	})

	t.Run("Simdjson", func(t *testing.T) {
		runSimdjsonShootout(t, libs)
	})
}

func runJSONTestSuiteShootout(t *testing.T, libs []officialLib) {
	dir := filepath.Join("..", "testdata", "official", "JSONTestSuite", "test_parsing")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read JSONTestSuite dir: %v", err)
	}

	type testFile struct {
		name string
		kind byte // 'y', 'n', 'i'
		data string
	}

	var files []testFile
	var yTotal, nTotal, iTotal int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		kind := e.Name()[0]
		switch kind {
		case 'y':
			yTotal++
		case 'n':
			nTotal++
		case 'i':
			iTotal++
		}
		files = append(files, testFile{name: e.Name(), kind: kind, data: string(raw)})
	}
	sort.Slice(files, func(a, b int) bool { return files[a].name < files[b].name })

	t.Logf("[nst/JSONTestSuite: %d files (y=%d, n=%d, i=%d)]", len(files), yTotal, nTotal, iTotal)

	for _, lib := range libs {
		var (
			yExact, ySemantic, yValid, yErr  int
			allErrNil, allErrNonNil          int
			invalidOut, invalidEmpty         int
			panics, recoveredPanics          int
			invalidSamples, yMismatchSamples []string
		)

		start := time.Now()
		for _, f := range files {
			out, pan, recPan, err := officialCallSafe(lib.fn, f.data)
			if pan {
				panics++
			}
			if recPan {
				recoveredPanics++
			}
			if err != nil {
				allErrNonNil++
				if f.kind == 'y' {
					yErr++
					if len(yMismatchSamples) < 5 {
						yMismatchSamples = append(yMismatchSamples, fmt.Sprintf("%s (err=%v)", f.name, err))
					}
				}
				continue
			}

			allErrNil++
			validOut := json.Valid([]byte(out))
			if !validOut {
				invalidOut++
				if out == "" {
					invalidEmpty++
				}
				if len(invalidSamples) < 5 {
					preview := out
					if len(preview) > 40 {
						preview = preview[:40] + "..."
					}
					invalidSamples = append(invalidSamples, fmt.Sprintf("%s -> %q", f.name, preview))
				}
			}
			if f.kind == 'y' {
				if validOut {
					yValid++
				}
				if out == f.data {
					yExact++
				}
				if officialJSONSemanticallyEqual(out, f.data) {
					ySemantic++
				} else if len(yMismatchSamples) < 5 {
					yMismatchSamples = append(yMismatchSamples, f.name)
				}
			}
		}
		wall := time.Since(start)

		t.Logf("  %-24s | y_exact=%d/%d y_sem=%d/%d y_valid=%d/%d y_err=%d | all_err_nil=%d all_err=%d | invalid_out=%d (empty=%d) | panics=%d (recovered=%d) | wall=%v",
			lib.name, yExact, yTotal, ySemantic, yTotal, yValid, yTotal, yErr,
			allErrNil, allErrNonNil, invalidOut, invalidEmpty, panics, recoveredPanics, wall.Round(time.Microsecond))
		if len(invalidSamples) > 0 {
			t.Logf("    invalid_out samples: %s", strings.Join(invalidSamples, "; "))
		}
		if len(yMismatchSamples) > 0 {
			t.Logf("    y_ semantic mismatch samples: %s", strings.Join(yMismatchSamples, "; "))
		}

		if lib.name == "jsonmend" {
			if yExact != yTotal {
				t.Errorf("jsonmend y_ exact preservation = %d/%d, want %d/%d", yExact, yTotal, yTotal, yTotal)
			}
			if panics != 0 || recoveredPanics != 0 {
				t.Errorf("jsonmend panics = %d (recovered %d), want 0", panics, recoveredPanics)
			}
			if invalidOut != 0 {
				t.Errorf("jsonmend err==nil invalid outputs = %d, want 0 (samples: %v)", invalidOut, invalidSamples)
			}
		}
	}
}

func runJosDeJongShootout(t *testing.T, libs []officialLib) {
	path := filepath.Join("..", "testdata", "official", "josdejong_jsonrepair.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read josdejong_jsonrepair.json: %v", err)
	}

	var suite struct {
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
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal josdejong_jsonrepair.json: %v", err)
	}

	t.Logf("[josdejong/jsonrepair: %d repairCases + %d throwCases]", len(suite.RepairCases), len(suite.ThrowCases))

	for _, lib := range libs {
		var (
			exact, semantic, validOut, invalidOut, errCnt int
			panics, recoveredPanics                       int
			missSamples                                   []string
		)

		start := time.Now()
		for _, tc := range suite.RepairCases {
			out, pan, recPan, err := officialCallSafe(lib.fn, tc.Input)
			if pan {
				panics++
			}
			if recPan {
				recoveredPanics++
			}
			if err != nil {
				errCnt++
				if len(missSamples) < 5 {
					missSamples = append(missSamples, fmt.Sprintf("%s: err=%v", tc.Test, err))
				}
				continue
			}
			if json.Valid([]byte(out)) {
				validOut++
			} else {
				invalidOut++
			}
			if out == tc.Expected {
				exact++
			}
			if officialJSONSemanticallyEqual(out, tc.Expected) {
				semantic++
			} else if len(missSamples) < 5 {
				missSamples = append(missSamples, fmt.Sprintf("%s: in=%q got=%q want=%q", tc.Test, tc.Input, out, tc.Expected))
			}
		}
		wall := time.Since(start)

		var throwErr, throwValid, throwInvalid int
		for _, tc := range suite.ThrowCases {
			out, pan, recPan, err := officialCallSafe(lib.fn, tc.Input)
			if pan {
				panics++
			}
			if recPan {
				recoveredPanics++
			}
			if err != nil {
				throwErr++
			} else if json.Valid([]byte(out)) {
				throwValid++
			} else {
				throwInvalid++
			}
		}

		t.Logf("  %-24s | exact=%d/%d semantic=%d/%d valid=%d err=%d invalid=%d | throw(err=%d valid=%d inv=%d) | panics=%d (rec=%d) | wall=%v",
			lib.name, exact, len(suite.RepairCases), semantic, len(suite.RepairCases),
			validOut, errCnt, invalidOut, throwErr, throwValid, throwInvalid,
			panics, recoveredPanics, wall.Round(time.Microsecond))
		if len(missSamples) > 0 {
			t.Logf("    sample misses: %s", strings.Join(missSamples, " | "))
		}
	}
}

func runMangiucugnaShootout(t *testing.T, libs []officialLib) {
	path := filepath.Join("..", "testdata", "official", "mangiucugna", "cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read mangiucugna/cases.json: %v", err)
	}

	var cases []struct {
		File     string `json:"file"`
		Line     int    `json:"line"`
		Input    string `json:"input"`
		Expected string `json:"expected"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("unmarshal mangiucugna/cases.json: %v", err)
	}

	nonEmptyTotal := 0
	emptyTotal := 0
	for _, tc := range cases {
		if tc.Expected == "" {
			emptyTotal++
		} else {
			nonEmptyTotal++
		}
	}

	t.Logf("[mangiucugna/json_repair: %d cases (%d JSON-expected, %d empty-expected) + valid.json (%d B) + invalid.json (%d B)]",
		len(cases), nonEmptyTotal, emptyTotal, len(officialMangiucugnaValid), len(officialMangiucugnaInval))

	for _, lib := range libs {
		var (
			semNonEmpty, validNonEmpty, errNonEmpty     int
			emptyOutOnEmpty, errOnEmpty, validOnEmpty   int
			invalidTotal, invalidEmpty, invalidNonEmpty int
			panics, recoveredPanics                     int
			missSamples                                 []string
		)

		start := time.Now()
		for _, tc := range cases {
			out, pan, recPan, err := officialCallSafe(lib.fn, tc.Input)
			if pan {
				panics++
			}
			if recPan {
				recoveredPanics++
			}
			if tc.Expected == "" {
				if err != nil {
					errOnEmpty++
				} else if out == "" {
					emptyOutOnEmpty++
					invalidTotal++
					invalidEmpty++
				} else if json.Valid([]byte(out)) {
					validOnEmpty++
				} else {
					invalidTotal++
					invalidNonEmpty++
				}
				continue
			}

			if err != nil {
				errNonEmpty++
				continue
			}
			if !json.Valid([]byte(out)) {
				invalidTotal++
				if out == "" {
					invalidEmpty++
				} else {
					invalidNonEmpty++
				}
				continue
			}
			validNonEmpty++
			if officialJSONSemanticallyEqual(out, tc.Expected) {
				semNonEmpty++
			} else if len(missSamples) < 4 {
				missSamples = append(missSamples, fmt.Sprintf("%s:%d in=%q got=%q want=%q", tc.File, tc.Line, tc.Input, out, tc.Expected))
			}
		}
		wall := time.Since(start)

		// valid.json
		vStart := time.Now()
		vOut, vPan, vRecPan, vErr := officialCallSafe(lib.fn, officialMangiucugnaValid)
		vWall := time.Since(vStart)
		vValid := vErr == nil && json.Valid([]byte(vOut))
		vExact := vErr == nil && vOut == officialMangiucugnaValid
		vSem := vErr == nil && officialJSONSemanticallyEqual(vOut, officialMangiucugnaValid)

		// invalid.json
		iStart := time.Now()
		iOut, iPan, iRecPan, iErr := officialCallSafe(lib.fn, officialMangiucugnaInval)
		iWall := time.Since(iStart)
		iValid := iErr == nil && json.Valid([]byte(iOut))
		iSemVsValid := iErr == nil && officialJSONSemanticallyEqual(iOut, officialMangiucugnaValid)

		if vPan || iPan {
			panics++
		}
		if vRecPan || iRecPan {
			recoveredPanics++
		}

		t.Logf("  %-24s | cases_sem=%d/%d (valid=%d err=%d) | empty9(err=%d empty=%d valid=%d) | invalid_out=%d (empty=%d nonEmpty=%d) | panics=%d (rec=%d) | wall=%v",
			lib.name, semNonEmpty, nonEmptyTotal, validNonEmpty, errNonEmpty,
			errOnEmpty, emptyOutOnEmpty, validOnEmpty,
			invalidTotal, invalidEmpty, invalidNonEmpty, panics, recoveredPanics, wall.Round(time.Microsecond))
		t.Logf("    valid.json:   ok=%v exact=%v sem=%v err=%v out_len=%d wall=%v", vValid, vExact, vSem, vErr, len(vOut), vWall.Round(time.Microsecond))
		t.Logf("    invalid.json: ok=%v sem_vs_valid=%v err=%v out_len=%d wall=%v", iValid, iSemVsValid, iErr, len(iOut), iWall.Round(time.Microsecond))
		if len(missSamples) > 0 {
			t.Logf("    sample misses: %s", strings.Join(missSamples, " | "))
		}
		if strings.HasPrefix(lib.name, "jsonmend") {
			if panics != 0 || recoveredPanics != 0 {
				t.Errorf("%s panics=%d (rec=%d)", lib.name, panics, recoveredPanics)
			}
			if invalidTotal != 0 {
				t.Errorf("%s invalid_out=%d", lib.name, invalidTotal)
			}
			if !vExact || !iValid || !iSemVsValid {
				t.Errorf("%s failed mangiucugna valid/invalid files: vExact=%v iValid=%v iSemVsValid=%v", lib.name, vExact, iValid, iSemVsValid)
			}
		}
	}
}

func runSimdjsonShootout(t *testing.T, libs []officialLib) {
	t.Logf("[simdjson real-world corpora: %d files (full + 75%% truncated)]", len(officialSimdjson))

	for _, c := range officialSimdjson {
		variants := []struct {
			label string
			input string
			valid bool
		}{
			{label: c.name + " (full)", input: c.rawStr, valid: c.wantValid},
			{label: c.name + " (trunc75)", input: c.trunc75St, valid: false},
		}

		for _, v := range variants {
			t.Logf("  -- %s (%d bytes, input_valid=%v) --", v.label, len(v.input), v.valid)
			for _, lib := range libs {
				start := time.Now()
				out, pan, recPan, err := officialCallSafe(lib.fn, v.input)
				wall := time.Since(start)

				status := "OK"
				exact := false
				sem := false
				if pan {
					status = "PANIC"
				} else if recPan {
					status = "RECOVERED_PANIC"
				} else if err != nil {
					status = "ERR: " + err.Error()
				} else if !json.Valid([]byte(out)) {
					status = fmt.Sprintf("INVALID_JSON(len=%d)", len(out))
				} else if v.valid {
					exact = out == v.input
					sem = exact || officialJSONSemanticallyEqual(out, v.input)
				}

				mbps := 0.0
				if wall > 0 {
					mbps = (float64(len(v.input)) / (1024 * 1024)) / wall.Seconds()
				}
				if v.valid {
					t.Logf("    %-24s | %-18s | exact=%-5v sem=%-5v | out_len=%7d | wall=%10v (%7.1f MiB/s)",
						lib.name, status, exact, sem, len(out), wall.Round(time.Microsecond), mbps)
				} else {
					t.Logf("    %-24s | %-18s | out_len=%7d | wall=%10v (%7.1f MiB/s)",
						lib.name, status, len(out), wall.Round(time.Microsecond), mbps)
				}

				if lib.name == "jsonmend" {
					if status != "OK" {
						t.Errorf("jsonmend failed on %s: %s", v.label, status)
					}
					if v.valid && !exact {
						t.Errorf("jsonmend altered valid corpus %s", v.label)
					}
				}
			}
		}
	}
}
