package bench_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	realalex "github.com/RealAlexandreAI/json-repair"
	"github.com/fgn/jsonmend"
	"github.com/kaptinlin/jsonrepair"
)

// Package-level sinks prevent dead-code elimination of benchmarked results.
var (
	sinkString string
	sinkBytes  []byte
	sinkBool   bool
	sinkInt    int
)

type repairWorkload struct {
	name      string
	input     string
	wantValid bool // true when input itself is already valid RFC 8259 JSON
}

var (
	payloadValidSmall200B          string
	payloadValidProse4KB           string
	payloadValidLarge100KB         string
	payloadTruncatedLLMStream4KB   string
	payloadMalformedLLMMarkdown2KB string
	payloadMalformedLarge50KB      string
	payloadNDJSON100Lines          string

	repairWorkloads []repairWorkload
)

func init() {
	payloadValidSmall200B = buildValidSmall200B()
	payloadValidProse4KB = buildValidProse4KB()
	payloadValidLarge100KB = buildValidLarge100KB()
	payloadTruncatedLLMStream4KB = buildTruncatedLLMStream4KB()
	payloadMalformedLLMMarkdown2KB = buildMalformedLLMMarkdown2KB()
	payloadMalformedLarge50KB = buildMalformedLarge50KB()
	payloadNDJSON100Lines = buildNDJSON100Lines()

	repairWorkloads = []repairWorkload{
		{name: "ValidSmall200B", input: payloadValidSmall200B, wantValid: true},
		{name: "ValidProse4KB", input: payloadValidProse4KB, wantValid: true},
		{name: "ValidLarge100KB", input: payloadValidLarge100KB, wantValid: true},
		{name: "TruncatedLLMStream4KB", input: payloadTruncatedLLMStream4KB, wantValid: false},
		{name: "MalformedLLMMarkdown2KB", input: payloadMalformedLLMMarkdown2KB, wantValid: false},
		{name: "MalformedLarge50KB", input: payloadMalformedLarge50KB, wantValid: false},
		{name: "NDJSON100Lines", input: payloadNDJSON100Lines, wantValid: false},
	}
}

func buildValidSmall200B() string {
	return `{"doc_id":1001,"run_id":2001,"kind":"release","status":"done","locale":"en-US","sections":{"summary":"Shard rebalance complete\nEnable write-ahead pool 500 ops/s."}}`
}

func buildValidProse4KB() string {
	return `{` +
		`"doc_id":1001,` +
		`"run_id":2001,` +
		`"kind":"release",` +
		`"metadata":{"region":"us-east-1","service":"storage-engine","v2":true,"count":7,"metrics":{"ratio":"128/76","p95_ms":74,"temp_c":37.4,"uptime_pct":97}},` +
		`"overview":"Cluster ingress reported elevated tail latency over the past 3 hours with intermittent queue saturation and non-fatal retries.\nLatency increases during snapshot compaction (2 concurrent shards) and cross-zone replication (2 followers).\nNo packet loss on the backbone, no leader elections, and rack temperature stayed steady (37.2 °C measured).\nCache hit rate moderate; heap stable at 78.5 GiB. Background scrubber ran longer than expected during peak traffic.\nBaseline: upgraded in 2024 (20 storage nodes). Throughput: 2 GB/s sustained.\nCoördinated rollout via staging café cluster; temporarily capped at 50% traffic to verify stability.\nOperators enabled adaptive backoff 100 ms per retry 1-2 attempts/req with moderate relief.",` +
		`"change_history":"2022: Migrated metadata store, managed by platform team.\n2023: Enabled incremental snapshots (CRC32C verified).\n2024: Upgraded consensus layer v2, without cross-region regressions.\n2025: Automated shard rebalance completed cleanly.\nNo known driver incompatibilities; noted retry amplification on oversized payloads (fixed in patch).",` +
		`"configuration":"- Worker pool 5 threads/core (primary/standby)\n- Flush interval 500 ms per shard batch\n- Read timeout 50 ms default\n- Compaction throttle 20 MB/s overnight\n- Adaptive backoff 100 ms/retry max 4 attempts\n- Checkpoint cadence 800 s per node",` +
		`"telemetry":"Overall health: nodes responsive, leader stable and synced, slight queue growth during snapshot flush.\nKey metrics: Ratio 128/76 ops | P95 74 ms steady | Temp. 37.4 °C | O₂-free cooling 97% nominal | IO 16 MB/s.\nNetwork: link0 link1 healthy, zero retransmits, socket buffers within budget.\nDisks: balanced throughput, sequential writes steady on both volumes with minor tail spikes on shard 4, no stall or queue timeout.\nMemory: flat RSS, normal GC pause times, zero OOM events, slab and page cache within limits.\nReplicas: minor replication lag on secondary nodes, catch-up smooth, heartbeats on all peers active.",` +
		`"diagnostics":"Bench (today): Throughput 8.4 GB/s | Ops 7.8 ×10⁹/day | P99 14 ms | Bandwidth 72 MiB/s per m² | Queue depth 680 req | Error rate 0.01%.\nTrace: steady pipeline 72 ms, balanced fan-out, normal lock hold times, zero deadlock warnings.\nProfiler: slightly elevated allocation ratio (0.53), minor contention on shared map, no goroutine leak or FD exhaustion.",` +
		`"root_cause":"1. Early queue buildup during overlapping compaction windows on busy shards under sustained write bursts.\n2. Secondary factor: aggressive client retry loops without jitter amplifying tail latency.\n3. Metadata cache v2 remains well within target bounds (hit rate 98.4%).",` +
		`"action_plan":"- Schedule load-test replay within 2 days to measure queue depth, lock contention, and tail latency.\n- Profile compaction bandwidth limits via staging harness.\n- Roll out adaptive pacing 20 ms/batch for 14 days; monitor daily and alert if P99 rises >2 ms over 3 days.\n- Audit metrics (CPU, RSS, IOPS/latency) 10 days after enabling pacing.\n- Follow-up review in 3 weeks to evaluate results and enable compression v2 if warranted.",` +
		`"executive_summary":"The service experienced brief tail-latency spikes during peak write load and background compaction.\nTraces and profiler snapshots point to mild queue buildup on two busy storage shards.\nWe are enabling paced compaction (20 MB/s, 1× concurrent) and running a replay benchmark plus lock-contention audit.\nIn 10 days we will review updated metrics and in 3 weeks finalize the rollout plan together.",` +
		`"tags":["storage","platform","compaction","review-3w","pacing"]` +
		`}`
}

func buildValidLarge100KB() string {
	var b strings.Builder
	b.Grow(110 * 1024)
	b.WriteByte('{')
	const numKeys = 500
	for i := 0; i < numKeys; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b,
			`"section_%03d":{"id":%d,"active":%t,"score":%.2f,"rate":"%d req/s","notes":"Node check #%d: ratio %d/%d ops, sync 98%%, temp 36.8 °C.\n- Keep pool settings unchanged.\n- Next review in %d days."}`,
			i, 10000+i, i%2 == 0, float64(i%100)+0.25, 10+(i%5)*5, i, 118+(i%25), 70+(i%15), 2+(i%6),
		)
	}
	b.WriteByte('}')
	return b.String()
}

func buildTruncatedLLMStream4KB() string {
	full := buildValidProse4KB()
	// Slice cleanly mid-string inside executive_summary after several \n escapes,
	// leaving unclosed string and unclosed root object.
	cut := strings.Index(full, "In 10 days")
	if cut <= 0 {
		panic("unexpected prose payload layout")
	}
	return full[:cut]
}

func buildMalformedLLMMarkdown2KB() string {
	var b strings.Builder
	b.Grow(2400)
	b.WriteString("```json\n")
	b.WriteString("{\n")
	b.WriteString("  // Generated release report draft\n")
	b.WriteString("  doc_id: 1001,\n")
	b.WriteString("  verified: True,\n")
	b.WriteString("  archived: False,\n")
	b.WriteString("  reviewer: None,\n")
	b.WriteString("  /* Multi-line block comment\n     explaining metadata fields */\n")
	b.WriteString("  kind: 'release',\n")
	b.WriteString("  sections: {\n")
	for i := 0; i < 11; i++ {
		fmt.Fprintf(&b,
			"    section_%02d: 'Shard note %d: ratio 126/78 ops, temp 37.1 °C.\\n- Limit 10 req/s enabled.\\n- Review in %d days.', // trailing comment\n",
			i, i, 2+(i%4),
		)
	}
	b.WriteString("    final_flags: [True, False, None, 'urgent',],\n")
	b.WriteString("  },\n")
	// Intentionally truncated mid-string without closing quote, brace, or closing fence.
	b.WriteString("  summary: 'Operators notified about rollout plan\\n- Follow-up review scheduled")
	return b.String()
}

func buildMalformedLarge50KB() string {
	var b strings.Builder
	b.Grow(56 * 1024)
	b.WriteString("{\n")
	b.WriteString("  // Large malformed payload (~50KB, ~300 keys) for pure repair-path throughput\n")
	const numKeys = 300
	for i := 0; i < numKeys; i++ {
		if i%10 == 0 {
			fmt.Fprintf(&b, "  /* batch %d report entries */\n", i/10)
		}
		boolLit := "True"
		if i%2 == 1 {
			boolLit = "False"
		}
		fmt.Fprintf(&b,
			"  entry_%03d: {id: %d, active: %s, reviewer: None, text: 'Note #%d: ratio %d/%d ops.\\n- Keep 10 req/s cap.\\n- Review in %d days.',}, // row %d\n",
			i, 20000+i, boolLit, i, 120+(i%20), 72+(i%12), 1+(i%6), i,
		)
	}
	// Truncate cleanly before closing brace to prevent any valid-JSON fast path.
	b.WriteString("  trailing_stream: 'Still streaming output\\n- Final line")
	return b.String()
}

func buildNDJSON100Lines() string {
	var b strings.Builder
	b.Grow(16 * 1024)
	for i := 0; i < 100; i++ {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b,
			`{"seq":%d,"section":"sec_%02d","status":"ready","chars":%d,"text":"Line %d: ratio %d/%d ops.\nAction: continue rollout."}`,
			i, i%10, 80+i, i, 118+(i%20), 70+(i%14),
		)
	}
	return b.String()
}

func TestBenchmarkWorkloadsSanity(t *testing.T) {
	for _, wl := range repairWorkloads {
		gotValid := json.Valid([]byte(wl.input))
		if gotValid != wl.wantValid {
			t.Errorf("%s: json.Valid=%v, want %v (len=%d)", wl.name, gotValid, wl.wantValid, len(wl.input))
		}
		t.Logf("%-24s %7d bytes  input_valid=%v", wl.name, len(wl.input), gotValid)
	}
}

func BenchmarkRepair(b *testing.B) {
	for _, wl := range repairWorkloads {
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
				out, err := jsonrepair.Repair(inStr)
				if err != nil {
					b.Fatalf("precheck kaptinlin/jsonrepair.Repair failed: %v", err)
				}
				if !json.Valid([]byte(out)) {
					b.Fatalf("precheck kaptinlin/jsonrepair.Repair produced invalid JSON (len=%d)", len(out))
				}

				b.ReportAllocs()
				b.SetBytes(int64(len(inStr)))
				b.ResetTimer()

				var localStr string
				var localLen int
				for i := 0; i < b.N; i++ {
					res, err := jsonrepair.Repair(inStr)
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

func BenchmarkValid(b *testing.B) {
	cases := []struct {
		name string
		data []byte
	}{
		{name: "ValidCheck4KB", data: []byte(payloadValidProse4KB)},
		{name: "ValidCheck100KB", data: []byte(payloadValidLarge100KB)},
	}

	for _, tc := range cases {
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
