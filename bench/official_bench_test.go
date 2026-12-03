package bench_test

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	realalex "github.com/RealAlexandreAI/json-repair"
	"github.com/fgn/jsonmend"
	kaptinlin "github.com/kaptinlin/jsonrepair"
)

type officialCorpus struct {
	name      string
	file      string
	raw       []byte
	rawStr    string
	trunc75   []byte
	trunc75St string
	wantValid bool
}

var (
	officialSimdjson          []officialCorpus
	officialSimdjsonByName    map[string]officialCorpus
	officialMangiucugnaValid  string
	officialMangiucugnaInval  string
	officialValidWorkloads    []repairWorkload
	officialRepairWorkloads   []repairWorkload
	officialValidCheckTargets []struct {
		name string
		data []byte
	}
)

func init() {
	specs := []struct {
		name      string
		file      string
		wantValid bool
	}{
		{name: "recipe_book", file: "recipe_book.json.gz", wantValid: true},
		{name: "github_events", file: "github_events.json.gz", wantValid: true},
		{name: "apache_builds", file: "apache_builds.json.gz", wantValid: true},
		{name: "amazon_cellphones_ndjson", file: "amazon_cellphones.ndjson.gz", wantValid: false},
		{name: "twitter", file: "twitter.json.gz", wantValid: true},
		{name: "citm_catalog", file: "citm_catalog.json.gz", wantValid: true},
		{name: "canada", file: "canada.json.gz", wantValid: true},
	}

	officialSimdjson = make([]officialCorpus, 0, len(specs))
	officialSimdjsonByName = make(map[string]officialCorpus, len(specs))

	for _, sp := range specs {
		raw := mustGunzip(filepath.Join("testdata", "simdjson", sp.file))
		cut := (len(raw) * 3) / 4
		t75 := raw[:cut]
		c := officialCorpus{
			name:      sp.name,
			file:      sp.file,
			raw:       raw,
			rawStr:    string(raw),
			trunc75:   t75,
			trunc75St: string(t75),
			wantValid: sp.wantValid,
		}
		officialSimdjson = append(officialSimdjson, c)
		officialSimdjsonByName[sp.name] = c
	}

	validBytes, err := os.ReadFile(filepath.Join("..", "testdata", "official", "mangiucugna", "valid.json"))
	if err != nil {
		panic("read mangiucugna/valid.json: " + err.Error())
	}
	officialMangiucugnaValid = string(validBytes)

	invalBytes, err := os.ReadFile(filepath.Join("..", "testdata", "official", "mangiucugna", "invalid.json"))
	if err != nil {
		panic("read mangiucugna/invalid.json: " + err.Error())
	}
	officialMangiucugnaInval = string(invalBytes)

	validNames := []string{
		"recipe_book",
		"github_events",
		"apache_builds",
		"twitter",
		"citm_catalog",
		"canada",
	}
	for _, name := range validNames {
		c := officialSimdjsonByName[name]
		officialValidWorkloads = append(officialValidWorkloads, repairWorkload{
			name:      name,
			input:     c.rawStr,
			wantValid: true,
		})
	}

	officialRepairWorkloads = []repairWorkload{
		{
			name:      "mangiucugna_invalid",
			input:     officialMangiucugnaInval,
			wantValid: false,
		},
		{
			name:      "github_events_trunc75",
			input:     officialSimdjsonByName["github_events"].trunc75St,
			wantValid: false,
		},
		{
			name:      "apache_builds_trunc75",
			input:     officialSimdjsonByName["apache_builds"].trunc75St,
			wantValid: false,
		},
		{
			name:      "amazon_cellphones_ndjson",
			input:     officialSimdjsonByName["amazon_cellphones_ndjson"].rawStr,
			wantValid: false,
		},
		{
			name:      "twitter_trunc75",
			input:     officialSimdjsonByName["twitter"].trunc75St,
			wantValid: false,
		},
	}

	officialValidCheckTargets = []struct {
		name string
		data []byte
	}{
		{name: "twitter", data: officialSimdjsonByName["twitter"].raw},
		{name: "citm_catalog", data: officialSimdjsonByName["citm_catalog"].raw},
		{name: "canada", data: officialSimdjsonByName["canada"].raw},
	}
}

func mustGunzip(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		panic("open " + path + ": " + err.Error())
	}
	defer func() { _ = f.Close() }()

	gr, err := gzip.NewReader(f)
	if err != nil {
		panic("gzip reader " + path + ": " + err.Error())
	}
	defer func() { _ = gr.Close() }()

	data, err := io.ReadAll(gr)
	if err != nil {
		panic("gunzip " + path + ": " + err.Error())
	}
	return data
}

func runOfficialRepairBench(b *testing.B, workloads []repairWorkload) {
	for _, wl := range workloads {
		inStr := wl.input
		inBytes := []byte(inStr)

		b.Run(wl.name, func(b *testing.B) {
			b.Run("jsonmend_Repair", func(b *testing.B) {
				out, err := jsonmend.Repair(inStr)
				if err != nil {
					b.Fatalf("precheck jsonmend.Repair failed: %v", err)
				}
				if !json.Valid([]byte(out)) {
					b.Fatalf("precheck jsonmend.Repair produced invalid JSON (len=%d)", len(out))
				}
				if wl.wantValid && out != inStr {
					b.Fatalf("precheck jsonmend.Repair altered valid JSON input")
				}

				runtime.GC()
				b.ReportAllocs()
				b.SetBytes(int64(len(inStr)))
				b.ResetTimer()

				var localStr string
				var localLen int
				for i := 0; i < b.N; i++ {
					res, err := jsonmend.Repair(inStr)
					if err != nil {
						b.Fatal(err)
					}
					localStr = res
					localLen += len(res)
				}
				sinkString = localStr
				sinkInt = localLen
			})

			b.Run("jsonmend_AppendRepair", func(b *testing.B) {
				buf := make([]byte, 0, len(inBytes)*2+64)
				out, err := jsonmend.AppendRepair(buf[:0], inBytes)
				if err != nil {
					b.Fatalf("precheck jsonmend.AppendRepair failed: %v", err)
				}
				if !json.Valid(out) {
					b.Fatalf("precheck jsonmend.AppendRepair produced invalid JSON (len=%d)", len(out))
				}
				if wl.wantValid && string(out) != inStr {
					b.Fatalf("precheck jsonmend.AppendRepair altered valid JSON input")
				}
				buf = out[:0]

				runtime.GC()
				b.ReportAllocs()
				b.SetBytes(int64(len(inBytes)))
				b.ResetTimer()

				var localLen int
				for i := 0; i < b.N; i++ {
					buf, err = jsonmend.AppendRepair(buf[:0], inBytes)
					if err != nil {
						b.Fatal(err)
					}
					localLen += len(buf)
				}
				sinkBytes = buf
				sinkInt = localLen
			})

			b.Run("kaptinlin_Repair", func(b *testing.B) {
				out, err := kaptinlin.Repair(inStr)
				if err != nil {
					b.Skipf("precheck kaptinlin.Repair error: %v", err)
				}
				if !json.Valid([]byte(out)) {
					b.Skipf("precheck kaptinlin.Repair produced invalid JSON (len=%d)", len(out))
				}

				runtime.GC()
				b.ReportAllocs()
				b.SetBytes(int64(len(inStr)))
				b.ResetTimer()

				var localStr string
				var localLen int
				for i := 0; i < b.N; i++ {
					res, err := kaptinlin.Repair(inStr)
					if err != nil {
						b.Fatal(err)
					}
					localStr = res
					localLen += len(res)
				}
				sinkString = localStr
				sinkInt = localLen
			})

			b.Run("RealAlexandreAI_RepairJSON", func(b *testing.B) {
				out, err := realalex.RepairJSON(inStr)
				if err != nil {
					b.Skipf("precheck RealAlexandreAI.RepairJSON error: %v", err)
				}
				if !json.Valid([]byte(out)) {
					b.Skipf("precheck RealAlexandreAI.RepairJSON produced invalid JSON (len=%d)", len(out))
				}

				runtime.GC()
				b.ReportAllocs()
				b.SetBytes(int64(len(inStr)))
				b.ResetTimer()

				var localStr string
				var localLen int
				for i := 0; i < b.N; i++ {
					res, err := realalex.RepairJSON(inStr)
					if err != nil {
						b.Fatal(err)
					}
					localStr = res
					localLen += len(res)
				}
				sinkString = localStr
				sinkInt = localLen
			})
		})
	}
}

func BenchmarkOfficialValid(b *testing.B) {
	runOfficialRepairBench(b, officialValidWorkloads)
}

func BenchmarkOfficialRepair(b *testing.B) {
	runOfficialRepairBench(b, officialRepairWorkloads)
}

func BenchmarkOfficialValidCheck(b *testing.B) {
	for _, tc := range officialValidCheckTargets {
		b.Run(tc.name, func(b *testing.B) {
			b.Run("jsonmend_Valid", func(b *testing.B) {
				if !jsonmend.Valid(tc.data) {
					b.Fatalf("precheck jsonmend.Valid returned false on valid %s", tc.name)
				}

				b.ReportAllocs()
				b.SetBytes(int64(len(tc.data)))
				b.ResetTimer()

				var localBool bool
				var localTrue int
				for i := 0; i < b.N; i++ {
					ok := jsonmend.Valid(tc.data)
					localBool = ok
					if ok {
						localTrue++
					}
				}
				if localTrue != b.N {
					b.Fatalf("unexpected false count: %d/%d", b.N-localTrue, b.N)
				}
				sinkBool = localBool
				sinkInt = localTrue
			})

			b.Run("stdlib_json_Valid", func(b *testing.B) {
				if !json.Valid(tc.data) {
					b.Fatalf("precheck encoding/json.Valid returned false on valid %s", tc.name)
				}

				b.ReportAllocs()
				b.SetBytes(int64(len(tc.data)))
				b.ResetTimer()

				var localBool bool
				var localTrue int
				for i := 0; i < b.N; i++ {
					ok := json.Valid(tc.data)
					localBool = ok
					if ok {
						localTrue++
					}
				}
				if localTrue != b.N {
					b.Fatalf("unexpected false count: %d/%d", b.N-localTrue, b.N)
				}
				sinkBool = localBool
				sinkInt = localTrue
			})
		})
	}
}
