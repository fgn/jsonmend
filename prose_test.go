package jsonmend_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/fgn/jsonmend"
)

var testdataFS = os.DirFS("testdata")

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := fs.ReadFile(testdataFS, name)
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return data
}

func TestMultilineProseFixtures(t *testing.T) {
	t.Parallel()

	t.Run("prose_valid_preserved_byte_for_byte", func(t *testing.T) {
		t.Parallel()

		raw := readTestdata(t, "prose_valid.json")
		if !jsonmend.Valid(raw) {
			t.Fatalf("Valid(prose_valid.json) = false, want true")
		}

		gotStr, err := jsonmend.Repair(string(raw))
		if err != nil {
			t.Fatalf("Repair(prose_valid.json) error: %v", err)
		}
		if gotStr != string(raw) {
			t.Fatalf("Repair(prose_valid.json) modified valid JSON")
		}

		gotBytes, err := jsonmend.RepairBytes(raw)
		if err != nil {
			t.Fatalf("RepairBytes(prose_valid.json) error: %v", err)
		}
		if !bytes.Equal(gotBytes, raw) {
			t.Fatalf("RepairBytes(prose_valid.json) modified valid JSON")
		}

		var sections map[string]string
		if err := json.Unmarshal(gotBytes, &sections); err != nil {
			t.Fatalf("unmarshal prose_valid.json: %v", err)
		}
		for _, key := range []string{"Summary", "History", "Configuration", "Telemetry", "Next Steps"} {
			val, ok := sections[key]
			if !ok {
				t.Fatalf("missing expected key %q", key)
			}
			if !strings.Contains(val, "\n") {
				t.Fatalf("section %q lost real newlines: %q", key, val)
			}
			wantLitNL := 0
			if key == "History" {
				// Intentional literal Windows path C:\notes\archive.txt contains "\n" in "\notes".
				wantLitNL = 1
			}
			if gotLitNL := strings.Count(val, `\n`); gotLitNL != wantLitNL {
				t.Fatalf("section %q literal \\n count = %d, want %d: %q", key, gotLitNL, wantLitNL, val)
			}
		}
		if !strings.Contains(sections["History"], `C:\notes\archive.txt`) {
			t.Fatalf("History lost literal backslash path: %q", sections["History"])
		}
	})

	t.Run("prose_truncated_mid_value", func(t *testing.T) {
		t.Parallel()

		raw := readTestdata(t, "prose_truncated_mid_value.json")
		if jsonmend.Valid(raw) {
			t.Fatalf("Valid(prose_truncated_mid_value.json) = true, want false")
		}

		repaired, err := jsonmend.Repair(string(raw))
		if err != nil {
			t.Fatalf("Repair(prose_truncated_mid_value.json) error: %v", err)
		}
		if !json.Valid([]byte(repaired)) {
			t.Fatalf("repaired output is not valid JSON: %s", repaired)
		}
		if strings.Contains(repaired, `\\n`) {
			t.Fatalf("repaired output introduced spurious \\\\n: %s", repaired)
		}

		var sections map[string]string
		if err := json.Unmarshal([]byte(repaired), &sections); err != nil {
			t.Fatalf("unmarshal repaired truncated mid-value: %v", err)
		}
		cfg := sections["Configuration"]
		if !strings.Contains(cfg, "10 req/s\n- Retries: 2x/req") || !strings.Contains(cfg, "recent update") {
			t.Fatalf("Configuration corrupted: %q", cfg)
		}
		if strings.Contains(cfg, `\n`) {
			t.Fatalf("Configuration contains literal \\n: %q", cfg)
		}
	})

	t.Run("prose_truncated_after_escape", func(t *testing.T) {
		t.Parallel()

		raw := readTestdata(t, "prose_truncated_after_escape.json")
		repaired, err := jsonmend.Repair(string(raw))
		if err != nil {
			t.Fatalf("Repair(prose_truncated_after_escape.json) error: %v", err)
		}
		if !json.Valid([]byte(repaired)) {
			t.Fatalf("repaired output is not valid JSON: %s", repaired)
		}
		if strings.Contains(repaired, `\\n`) {
			t.Fatalf("repaired output introduced spurious \\\\n: %s", repaired)
		}

		var sections map[string]string
		if err := json.Unmarshal([]byte(repaired), &sections); err != nil {
			t.Fatalf("unmarshal repaired truncated after escape: %v", err)
		}
		nextSteps := sections["Next Steps"]
		if !strings.HasSuffix(nextSteps, "public/plan.txt\n") {
			t.Fatalf("Next Steps lost trailing newline escape: %q", nextSteps)
		}
		if strings.Contains(nextSteps, `\n`) {
			t.Fatalf("Next Steps contains literal \\n: %q", nextSteps)
		}
	})

	t.Run("prose_malformed_llm_extract", func(t *testing.T) {
		t.Parallel()

		raw := readTestdata(t, "prose_malformed_llm.txt")
		opts := jsonmend.Options{ExtractJSON: true}
		repaired, err := opts.Repair(string(raw))
		if err != nil {
			t.Fatalf("ExtractJSON.Repair(prose_malformed_llm.txt) error: %v", err)
		}
		if !json.Valid([]byte(repaired)) {
			t.Fatalf("repaired LLM output is not valid JSON: %s", repaired)
		}
		if strings.Contains(repaired, `\\n`) {
			t.Fatalf("repaired LLM output introduced spurious \\\\n: %s", repaired)
		}

		var doc struct {
			Summary       string  `json:"Summary"`
			Configuration string  `json:"Configuration"`
			History       string  `json:"History"`
			NextSteps     string  `json:"Next Steps"`
			Verified      bool    `json:"verified"`
			PendingReview bool    `json:"pending_review"`
			ExtraNote     *string `json:"extra_note"`
		}
		if err := json.Unmarshal([]byte(repaired), &doc); err != nil {
			t.Fatalf("unmarshal repaired LLM output: %v", err)
		}
		if !doc.Verified || doc.PendingReview || doc.ExtraNote != nil {
			t.Fatalf("unexpected boolean/null fields: %+v", doc)
		}
		for name, val := range map[string]string{
			"Summary":       doc.Summary,
			"Configuration": doc.Configuration,
			"History":       doc.History,
			"Next Steps":    doc.NextSteps,
		} {
			if !strings.Contains(val, "\n") {
				t.Fatalf("field %q missing real newline: %q", name, val)
			}
			if strings.Contains(val, `\n`) {
				t.Fatalf("field %q contains literal \\n: %q", name, val)
			}
		}
	})

	t.Run("prose_ndjson", func(t *testing.T) {
		t.Parallel()

		raw := readTestdata(t, "prose_ndjson.txt")
		repaired, err := jsonmend.Repair(string(raw))
		if err != nil {
			t.Fatalf("Repair(prose_ndjson.txt) error: %v", err)
		}
		if !json.Valid([]byte(repaired)) {
			t.Fatalf("repaired NDJSON is not valid JSON: %s", repaired)
		}
		if strings.Contains(repaired, `\\n`) {
			t.Fatalf("repaired NDJSON introduced spurious \\\\n: %s", repaired)
		}

		var rows []struct {
			Section string `json:"section"`
			Text    string `json:"text"`
		}
		if err := json.Unmarshal([]byte(repaired), &rows); err != nil {
			t.Fatalf("unmarshal repaired NDJSON: %v", err)
		}
		if len(rows) != 3 {
			t.Fatalf("got %d NDJSON rows, want 3", len(rows))
		}
		for _, r := range rows {
			if !strings.Contains(r.Text, "\n") || strings.Contains(r.Text, `\n`) {
				t.Fatalf("NDJSON row %q newline corruption: %q", r.Section, r.Text)
			}
		}
	})
}

func TestProseExhaustivePrefixTruncation(t *testing.T) {
	t.Parallel()

	raw := string(readTestdata(t, "prose_valid.json"))
	for cut := 1; cut < len(raw); cut++ {
		if !utf8.RuneStart(raw[cut]) {
			continue
		}
		prefix := raw[:cut]
		repaired, err := jsonmend.Repair(prefix)
		if err != nil {
			t.Fatalf("prefix cut=%d (%q) returned error: %v", cut, prefix[max(0, cut-30):], err)
		}
		if !json.Valid([]byte(repaired)) {
			t.Fatalf("prefix cut=%d produced invalid JSON: %s", cut, repaired)
		}
	}
}
