# jsonmend

**Fast, zero-dependency, 100% pure-Go RFC 8259 JSON validator and repair engine for LLM streams and real-world JSON.**

[![Go 1.27+](https://img.shields.io/badge/Go-1.27.4%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-0-brightgreen)](#core-guarantees)
[![Pure Go](https://img.shields.io/badge/pure%20Go-CGO__ENABLED%3D0%20%7C%200%20.s%20files-blue)](#how-it-works)
[![License: MIT](https://img.shields.io/badge/license-MIT-lightgrey)](LICENSE)

`jsonmend` validates and repairs malformed, truncated, and LLM-generated JSON-like input into strict [RFC 8259](https://datatracker.ietf.org/doc/html/rfc8259) JSON — **without ever corrupting valid JSON**, without allocating on valid inputs or buffer-reused repairs, and at **up to 8.7 GB/s** using pure Go (`CGO_ENABLED=0`, zero `.s` assembly files).

- **Zero-harm valid JSON**: Already-valid RFC 8259 JSON is returned byte-for-byte unchanged (`0 B/op`, `0 allocs/op`).
- **Universal validity**: Whenever `Repair`, `RepairBytes`, or `AppendRepair` returns `err == nil`, the output is guaranteed to satisfy `encoding/json.Valid(out) == true`.
- **Two pure-Go engines**: Default builds use a portable zero-flag **SWAR** engine (`5.6 GB/s` 4 KB `Valid`, `3.8 GB/s` `canada.json` — **4.4–5.1x** faster than Go 1.27 `encoding/json.Valid` on every architecture). On Go 1.27+ `amd64`, opting into `GOEXPERIMENT=simd` enables a pure-Go `simd/archsimd` **AVX2** engine (`8.7 GB/s` 4 KB `Valid`/`Repair`, `5.4 GB/s` `canada.json`, `3.1 GB/s` multilingual UTF-8 `twitter.json`) with automatic runtime AVX2 detection.

---

## Contents

- [Quick Start](#quick-start)
- [Why jsonmend?](#why-jsonmend)
- [Core Guarantees](#core-guarantees)
- [How It Works](#how-it-works)
- [API Guide](#api-guide)
- [CLI Reference](#cli-reference)
- [Supported Repairs](#supported-repairs)
- [Correctness Shootout](#correctness-shootout)
- [Benchmarks](#benchmarks)
- [Testing, Fuzzing & Reproducing Benchmarks](#testing-fuzzing--reproducing-benchmarks)
- [License](#license)

---

## Quick Start

```bash
go get github.com/fgn/jsonmend
```

Requires **Go 1.27.4+**. Optional pure-Go AVX2 hardware acceleration on `amd64`:

```bash
GOEXPERIMENT=simd go build ./...
```

```go
package main

import (
	"fmt"
	"log"

	"github.com/fgn/jsonmend"
)

func main() {
	// Repair unquoted keys, single quotes, Python literals, trailing commas, and truncation.
	out, err := jsonmend.Repair(`{name: 'Ada', active: True, tags: ['math',]`)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(out)
	// {"name": "Ada", "active": true, "tags": ["math"]}

	// Zero-allocation RFC 8259 validation (up to 7.9x faster than encoding/json.Valid).
	fmt.Println(jsonmend.ValidString(out))
	// true
}
```

---

## Why jsonmend?

Existing Go JSON repair libraries (`kaptinlin/jsonrepair v0.4.10` and `RealAlexandreAI/json-repair v0.0.19`) suffer from two structural problems in streaming and LLM workloads:

### 1. Silent corruption of already-valid JSON

| Valid RFC 8259 Input | `jsonmend` | `kaptinlin v0.4.10` | `RealAlexandreAI v0.0.19` |
| --- | --- | --- | --- |
| `["hello,"]` | `["hello,"]` (exact) | `["hello"]` (strips inner comma) | `["hello,"]` |
| `{"notes": "10 req/s\n- Recent deploy\n- History ok"}` | **Byte-identical** | Corrupted (`\n` -> `\\n` via path heuristic) | Re-encodes / reorders keys |
| `github_events.json` (65 KB valid) | **Byte-identical** (65,132 B) | Corrupted (`65,132 -> 65,232 B`) | **Truncated 71%** (`65 KB -> 15 KB` at ` ``` ` in issue body) |
| `twitter.json` (631 KB valid UTF-8) | **Byte-identical** | Byte-identical (`830 ms`, `13.6 GB` alloc) | Mangled full-width CJK punctuation (`｛｝［］：，；`) |
| `nst/JSONTestSuite` (318 files) | **0** invalid outputs | **7** invalid JSON outputs with `err == nil` | 16/95 `y_` files altered |

### 2. Quadratic memory blowups and slow streaming repair

- `kaptinlin/jsonrepair v0.4.10` converts input to `[]rune` and rebuilds its output buffer on every object comma and NDJSON line — allocating **13.6 GB** on 631 KB `twitter.json` (`830 ms`) and **47.6 GB** on 1.73 MB `citm_catalog.json` (`3.54 s`).
- `RealAlexandreAI/json-repair v0.0.19` runs multiple string normalization passes before checking `json.Valid`, then decodes into `any` and re-marshals.
- `jsonmend` stays byte-oriented and strictly **O(n)** — validating `citm_catalog.json` in **482 µs (`0 B`, `0 allocs`)** and repairing 4 KB truncated LLM streams in **438 ns (`0 B`, `0 allocs` with `AppendRepair`)**.

---

## Core Guarantees

- **Zero-harm valid JSON identity**: Valid RFC 8259 JSON is returned byte-for-byte unchanged (`0 allocs/op` for `Repair`, `AppendRepair`, `Valid`, and `ValidString`). Key order, whitespace, number formatting, and Unicode escapes are preserved verbatim.
- **Universal RFC 8259 output validity**: Whenever `Repair`, `RepairBytes`, or `AppendRepair` returns `err == nil`, `encoding/json.Valid(out)` is guaranteed `true`. Verified across **24M+** Go fuzz executions, **600k+** adversarial and SWAR-vs-AVX2 differential cases under `-race -gcflags=all=-d=checkptr`, and **922** vendored external test files.
- **No escape mangling**: Valid JSON escapes (`\"`, `\\`, `\/`, `\b`, `\f`, `\n`, `\r`, `\t`, `\uXXXX`) are preserved verbatim even inside truncated or malformed strings.
- **Strict O(n) bounds & depth protection**: Enforces `MaxDepth` (default `10000`) uniformly across objects, arrays, JSONP/function wrappers, and NDJSON array wrapping.
- **Zero external dependencies & 100% pure Go**: Root module `github.com/fgn/jsonmend` depends only on the Go standard library (`bench/` is an isolated comparison sub-module). Compiles cleanly with `CGO_ENABLED=0` on `amd64`, `arm64`, `s390x`, and other Go targets with **0 `.s` assembly files**.

---

## How It Works

`jsonmend` routes every input through a single-pass fast scanner before ever touching the full repair parser:

```text
Input ([]byte or string)
  │
  ▼
Single-Pass Fast Scanner (64B AVX2 w/ GOEXPERIMENT=simd, or 64-bit SWAR default)
  ├── Valid RFC 8259 ─────────────► Return input unchanged (0 B, 0 allocs)
  ├── Clean Mid-Stream Truncation ► Single bulk memmove + bitset closers (0 allocs Append / 1 alloc Repair)
  ├── Multi-Line Valid NDJSON ────► Batched line-cut pass + single memmove array wrap
  └── Syntax Error at offset K ───►
        ├── K >= 512 (late error) ► Verify prefix fixed point, bulk-copy src[:commitPos], resume mid-stack
        └── Early error / prose ──► O(n) single-pass byte-oriented repair parser
```

### Portable SWAR Engine (default `go build`, all architectures)
- **9-op borrow-exploiting SWAR string predicate** with hoisted register constants (no inner-loop 64-bit `MOVABS` rematerialization) and portable SWAR-`VPMOVMSKB` (`(bad * 0x0002040810204081) >> 56`) 16-byte unified escape/quote/UTF-8 draining.
- **6-byte SWAR CJK fast loop** for dense 3-byte UTF-8 text (`twitter.json`).
- **Shift-register `uint64` LIFO bit-stack** (zero stack-array zeroing for depths `0..64`, cold overflow path above 64).
- **SWAR coordinate-array scanner** (`scanCoordArraySWAR`) for dense numeric arrays (`canada.json` at **3.8 GB/s** with zero SIMD flags).

### Pure-Go AVX2 Engine (`GOEXPERIMENT=simd` on Go 1.27+ `amd64`)
- Built exclusively with Go 1.27's standard library [`simd/archsimd`](https://pkg.go.dev/simd/archsimd) package — zero `cgo`, zero `.s` assembly, and runtime `archsimd.X86.AVX2()` dispatch (safely falls back to SWAR on pre-AVX2 CPUs).
- **Zero-spill 64-byte Langdale-Lemire two-stage `VPSHUFB` engine** (`valid_simd.go`) with bitset container stack and `ClearAVXUpperBits()` (`VZEROUPPER`) before returning to Go / `runtime.memmove`.
- **Tight `VPTEST` + 2-`VPMOVMSKB` string-interior loop** (0 `VPMOVMSKB` on clean 64-byte prose blocks, inline escape + 2/3/4-byte UTF-8 draining for multiline text).
- **Keiser-Lemire branchless 64-byte AVX2 UTF-8 automaton** (`scan_simd.go`) for heavy multilingual/CJK/emoji strings.
- **Bit-parallel 64-byte `VPSHUFB` + `VPSADBW` nested number-array DFA** (`scanNumberArrayFast`) for GeoJSON/telemetry float arrays.
- **Batched AVX2 NDJSON scanner** (`ndjson_simd.go`) validating up to 1,024 lines per batch before a single `VZEROUPPER` + bulk copy.

---

## API Guide

### Streaming LLM Chunks (Zero Allocations)

For token-by-token or chunk-by-chunk LLM streaming, reuse a single `[]byte` buffer with `AppendRepair`:

```go
var buf []byte
for chunk := range llmStream {
	var err error
	buf, err = jsonmend.AppendRepair(buf[:0], chunk)
	if err != nil {
		// Wait for more tokens or inspect *jsonmend.Error
		continue
	}
	renderPartialJSON(buf)
}
```

### Repairing `string` and `[]byte`

```go
// Repair returns text unchanged (0 allocs) if already valid RFC 8259 JSON.
fixedStr, err := jsonmend.Repair(rawText)

// RepairBytes always returns a fresh []byte that never aliases src.
fixedBytes, err := jsonmend.RepairBytes(rawBytes)
```

### Extracting JSON from LLM Prose

By default, `Repair` repairs JSON-like inputs (including markdown fences ` ```json ... ``` `). Set `ExtractJSON: true` to locate and repair the first JSON value or fenced block embedded inside surrounding conversational text:

```go
opts := jsonmend.Options{
	ExtractJSON: true,
}

input := "Sure! Here is the structured result:\n```json\n{status: 'ok', items: [1, 2,]}\n```\nLet me know if you need changes."
out, err := opts.Repair(input)
// {"status": "ok", "items": [1, 2]}
```

### Fast Zero-Alloc RFC 8259 Validation

Drop-in replacement for `encoding/json.Valid` with an additional zero-allocation `string` entry point and configurable `MaxDepth`:

```go
okBytes := jsonmend.Valid(data)
okStr   := jsonmend.ValidString(text)

strict := jsonmend.Options{MaxDepth: 64}
okBounded := strict.ValidString(text)
```

### Options & Error Handling

```go
type Options struct {
	// MaxDepth bounds nested containers (objects, arrays, function wrappers).
	// Values <= 0 use DefaultMaxDepth (10000).
	MaxDepth int

	// ExtractJSON locates and repairs the first JSON value or fenced code block
	// embedded inside surrounding non-JSON text (such as LLM prose).
	ExtractJSON bool

	// EscapeControlChars escapes raw control characters in U+0000..U+001F
	// (other than \b, \f, \n, \r, \t which are always escaped) as \u00xx
	// instead of returning ErrInvalidCharacter.
	EscapeControlChars bool
}
```

Non-repairable inputs return `*jsonmend.Error` with a 0-based byte `Position` and `Unwrap()` support for `errors.Is` / `errors.As`:

```go
_, err := jsonmend.Repair("")
if errors.Is(err, jsonmend.ErrUnexpectedEnd) {
	var mendErr *jsonmend.Error
	if errors.As(err, &mendErr) {
		fmt.Printf("failed at byte %d: %v\n", mendErr.Position, mendErr.Message)
	}
}
```

Sentinel errors:

| Sentinel | Meaning |
| --- | --- |
| `ErrUnexpectedEnd` | Input ended before a JSON value could be formed (e.g. empty/whitespace-only) |
| `ErrObjectKeyExpected` | Object key could not be parsed |
| `ErrColonExpected` | Object key is not followed by a colon |
| `ErrInvalidCharacter` | Raw control character `< 0x20` inside string (when `EscapeControlChars` is `false`) |
| `ErrUnexpectedCharacter` | Character that cannot be repaired in context |
| `ErrInvalidUnicode` | Malformed `\uXXXX` escape sequence |
| `ErrMaxDepthExceeded` | Container nesting exceeds `MaxDepth` |

### Allocation Contract

| Call | Valid RFC 8259 | Truncated / Malformed |
| --- | --- | --- |
| `Valid` / `ValidString` | `0 B/op`, `0 allocs` | `0 B/op`, `0 allocs` |
| `Repair(string)` | `0 B/op`, `0 allocs` (returns `text`) | `1 alloc/op` (output string) |
| `AppendRepair(buf[:0], src)` | `0 B/op`, `0 allocs` (with capacity) | `0 B/op`, `0 allocs` (with capacity) |
| `RepairBytes(src)` | `1 alloc/op` (fresh copy, never aliases `src`) | `1 alloc/op` |

---

## CLI Reference

```bash
go install github.com/fgn/jsonmend/cmd/jsonmend@latest
```

```bash
# Repair from stdin or a file
echo "{a: 'b', ok: True,}" | jsonmend
jsonmend broken.json > fixed.json

# Extract JSON from LLM markdown/prose
jsonmend -extract llm_response.txt

# Validate strict RFC 8259 JSON in CI / scripts
jsonmend -check -max-depth 128 payload.json
```

| Flag | Default | Description |
| --- | --- | --- |
| `-extract` | `false` | Extract and repair the first JSON value or fenced block from surrounding text |
| `-escape-control` | `false` | Escape raw `U+0000..U+001F` control chars as `\u00xx` |
| `-max-depth N` | `10000` | Maximum container nesting depth |
| `-check` | `false` | Validate strict RFC 8259 JSON without printing output |

Exit codes: `0` on valid/repaired output, `1` on invalid JSON (`-check`) or I/O/repair error, `2` on flag/usage error. Pass `-` or omit the file argument to read from `stdin`.

---

## Supported Repairs

| Category | Malformed Input | Repaired RFC 8259 Output |
| --- | --- | --- |
| Truncated strings & containers | `{"msg": "hello\nworld` | `{"msg": "hello\nworld"}` |
| Quotes, Python literals, commas | `{name: 'Ada', active: True, tags: ['math',]` | `{"name": "Ada", "active": true, "tags": ["math"]}` |
| Comments, `undefined`, numbers | `/* note */ {a: undefined, b: .5, c: 2e+}` | ` {"a": null, "b": 0.5, "c": 2e+0}` |
| Leading-zero & trailing-dot numbers | `{a: 0789, b: 2.}` | `{"a": "0789", "b": 2.0}` |
| JSONP, MongoDB, regex literals | `callback({id: NumberLong(42), re: /abc/gi});` | `{"id": 42, "re": "/abc/gi"}` |
| Unquoted URLs & string concat | `{"url": https://example.com/a?b=1, "text": "a" + "b"}` | `{"url": "https://example.com/a?b=1", "text": "ab"}` |
| Ellipsis placeholders | `[1, 2, ...]` | `[1, 2 ]` |
| HTML-entity quotes | `&quot;hello&quot;` | `"hello"` |
| NDJSON / multi-root values | `{"a":1}` + newline + `{"a":2}` | `[\n{"a":1},\n{"a":2}\n]` |
| Smart quotes, backticks, unescaped inner quotes | `“a”`, `` `b` ``, `"say "hi""` | Normalized valid double-quoted strings |
| Markdown fences & prose | ```` ```json {a: 1} ``` ```` | `{"a": 1}` (prose via `ExtractJSON: true`) |
| Raw control chars & Unicode WS | Raw tabs/newlines in strings, `U+00A0`, `U+FEFF` | Escaped `\t`/`\n` (all `< 0x20` with `EscapeControlChars`) & ASCII WS |

---

## Correctness Shootout

All official external suites are vendored in [`testdata/official/`](testdata/official) and [`bench/testdata/simdjson/`](bench/testdata/simdjson) and verified via `go test ./...` and `(cd bench && go test -v ./...)`.

| Suite | `jsonmend` | `kaptinlin/jsonrepair v0.4.10` | `RealAlexandreAI/json-repair v0.0.19` |
| --- | --- | --- | --- |
| [`nst/JSONTestSuite`](https://github.com/nst/JSONTestSuite) (318 parsing + 22 transform) | **95/95** `y_` exact, **188/188** `n_` reject, **0** invalid out | 95/95 `y_`, **7** invalid JSON out (`err == nil`) | 79/95 `y_` exact (95/95 sem), 0 invalid out |
| [`josdejong/jsonrepair`](https://github.com/josdejong/jsonrepair) (436 upstream cases) | **436/436** sem (**435/436** exact), **0** invalid | 402/436 sem (401 exact), **11** invalid | 248/436 sem (146 exact), 0 invalid |
| [`mangiucugna/json_repair`](https://github.com/mangiucugna/json_repair) (159 JSON cases + files) | **87/159** (`ExtractJSON`), **0** invalid, `invalid.json` exact | 80/159, **1** invalid | 83/159, corrupts own `invalid.json` |
| [`simdjson`](https://github.com/simdjson/simdjson-data) 7 corpora (full + 75% trunc = 14 runs) | **14/14 PASS**, **6/6** valid exact | Corrupts `github_events.json`; 47.6 GB alloc on `citm` | Truncates 71% of `github_events.json`; mangles `twitter.json` |
| Escape & edge-case shootout (`TestKnownBugsHeadToHead`, 12 cases) | **12/12 PASS** | **2/12** (`\n -> \\n`, strips inner commas, invalid JSON) | — |

---

## Benchmarks

Measured in [`bench/`](bench) on **Intel Core i9-14900HX** (`linux/amd64`, Go `1.27.4`, pinned to P-core 0 via `taskset -c 0 -test.cpu=1`, 3-round interleaved medians, `0` errors). Both **SWAR** (default pure Go, zero build flags) and **AVX2** (`GOEXPERIMENT=simd` pure Go `simd/archsimd`) allocate `0 B/op` on valid `Repair`, all `AppendRepair`, and `Valid`, and `1 alloc/op` on broken/truncated `Repair`.

### Streaming & LLM Workloads

| Workload | `jsonmend` SWAR | `jsonmend` AVX2 (`GOEXPERIMENT=simd`) | `kaptinlin v0.4.10` | `RealAlexandreAI v0.0.19` |
| --- | ---: | ---: | ---: | ---: |
| `ValidSmall200B` (`Repair`, 0 alloc) | 105 ns (1,689 MB/s) | **81.1 ns (2,194 MB/s)** | 6.04 µs (**74.4x**) | 6.19 µs (**76.3x**) |
| `ValidProse4KB` (`Repair`, 0 alloc) | 829 ns (4,630 MB/s) | **439 ns (8,734 MB/s)** | 94.4 µs (**215x**) | 59.9 µs (**136x**) |
| `ValidLarge100KB` (`Repair`, 0 alloc) | 42.1 µs (2,400 MB/s) | **30.5 µs (3,312 MB/s)** | 77.9 ms (**2,551x**) | 2.58 ms (**84.4x**) |
| `TruncatedLLMStream4KB` (`Append`, 0 alloc) | 864 ns (4,257 MB/s) | **438 ns (8,400 MB/s)** | 82.7 µs (**189x**) | 79.2 µs (**181x**) |
| `TruncatedLLMStream4KB` (`Repair`, 1 alloc) | 1.12 µs (3,287 MB/s) | **935 ns (3,934 MB/s)** | 82.7 µs (**88.5x**) | 79.2 µs (**84.7x**) |
| `MalformedLLMMarkdown2KB` (`Append`, 0 alloc) | 1.70 µs (1,081 MB/s) | **1.63 µs (1,133 MB/s)** | 55.6 µs (**34.2x**) | 51.6 µs (**31.8x**) |
| `MalformedLarge50KB` (`Append`, 0 alloc) | **72.7 µs (629 MB/s)** | 74.2 µs (616 MB/s) | 9.91 ms (**136x**) | 1.53 ms (**21.0x**) |
| `NDJSON100Lines` (`Append`, 0 alloc) | 7.44 µs (1,635 MB/s) | **5.19 µs (2,343 MB/s)** | 1.71 ms (**330x**) | 392 µs (**75.6x**) |

### Official `simdjson` Real-World Corpora

| Workload | `jsonmend` SWAR | `jsonmend` AVX2 (`GOEXPERIMENT=simd`) | `kaptinlin v0.4.10` | `RealAlexandreAI v0.0.19` |
| --- | ---: | ---: | ---: | ---: |
| `recipe_book.json` (30 KB valid) | 14.2 µs (2,116 MB/s) | **9.08 µs (3,307 MB/s)** | 2.92 ms (**322x**) | 591 µs (**65.1x**) |
| `github_events.json` (65 KB valid) | 24.3 µs (2,686 MB/s) | **16.8 µs (3,873 MB/s)** | 12.2 ms\* (**725x**) | 676 µs\* (**40.2x**) |
| `apache_builds.json` (127 KB valid) | 65.4 µs (1,947 MB/s) | **40.8 µs (3,122 MB/s)** | 40.2 ms (**986x**) | 2.53 ms (**62.1x**) |
| `twitter.json` (631 KB valid UTF-8) | 279 µs (2,267 MB/s) | **219 µs (2,887 MB/s)** | 830 ms / 13.6 GB (**3,794x**) | 12.8 ms\* (**58.5x**) |
| `citm_catalog.json` (1.73 MB valid) | 569 µs (3,035 MB/s) | **482 µs (3,585 MB/s)** | 3.54 s / 47.6 GB (**7,348x**) | 30.2 ms (**62.7x**) |
| `canada.json` (2.25 MB floats valid) | 617 µs (3,649 MB/s) | **418 µs (5,383 MB/s)** | 30.5 ms (**73.0x**) | 65.1 ms (**156x**) |
| `github_events_trunc75` (49 KB, `Append`) | 19.2 µs (2,538 MB/s) | **12.4 µs (3,938 MB/s)** | 7.88 ms (**635x**) | 646 µs\* (**52.1x**) |
| `apache_builds_trunc75` (95 KB, `Append`) | 50.3 µs (1,897 MB/s) | **31.8 µs (2,998 MB/s)** | 24.7 ms (**776x**) | 2.54 ms (**79.8x**) |
| `twitter_trunc75` (474 KB, `Append`) | 219 µs (2,160 MB/s) | **167 µs (2,836 MB/s)** | 452 ms / 7.6 GB (**2,706x**) | 12.6 ms\* (**75.4x**) |
| `amazon_cellphones.ndjson` (278 KB, `Append`) | 101 µs (2,753 MB/s) | **95.1 µs (2,919 MB/s)** | 72.1 ms (**758x**) | 6.59 ms (**69.3x**) |
| `mangiucugna/invalid.json` (9 KB, `Append`) | 10.8 µs (843 MB/s) | **7.13 µs (1,271 MB/s)** | 548 µs (**76.8x**) | 238 µs\* (**33.4x**) |

*\* Marks competitor runs that silently corrupt or truncate output.*

### `jsonmend.Valid` vs Go 1.27.4 `encoding/json.Valid` (`0 B / 0 allocs`)

| Workload | `jsonmend` SWAR | `jsonmend` AVX2 | Go 1.27.4 `encoding/json.Valid` | Speedup (SWAR / AVX2) |
| --- | ---: | ---: | ---: | ---: |
| `ValidCheck4KB` (3.8 KB) | 689 ns (5,572 MB/s) | **442 ns (8,677 MB/s)** | 3.51 µs (1,095 MB/s) | **5.09x** / **7.93x** |
| `ValidCheck100KB` (112 KB) | 41.3 µs (2,447 MB/s) | **31.1 µs (3,250 MB/s)** | 130.1 µs (777 MB/s) | **3.15x** / **4.18x** |
| `twitter.json` (631 KB) | 274 µs (2,308 MB/s) | **206 µs (3,058 MB/s)** | 607 µs (1,041 MB/s) | **2.22x** / **2.94x** |
| `citm_catalog.json` (1.73 MB) | 541 µs (3,193 MB/s) | **468 µs (3,687 MB/s)** | 1.13 ms (1,535 MB/s) | **2.08x** / **2.40x** |
| `canada.json` (2.25 MB) | 590 µs (3,815 MB/s) | **414 µs (5,439 MB/s)** | 2.62 ms (859 MB/s) | **4.44x** / **6.33x** |

---

## Testing, Fuzzing & Reproducing Benchmarks

With [`mise`](https://mise.jdx.dev/) (pinned Go `1.27.4` + `golangci-lint` `2.15.0` in [`mise.toml`](mise.toml)):

```bash
mise install          # install pinned go & golangci-lint
mise run format       # format root and bench modules (gofmt + goimports)
mise run lint         # go vet + golangci-lint (SWAR, GOEXPERIMENT=simd, and bench/)
mise run test         # -race -d=checkptr tests (SWAR + AVX2) and bench tests
mise run check        # full CI gate: format:check + lint + test + test:cross
FUZZTIME=30s mise run fuzz
mise run bench        # AVX2 benchmarks (or mise run bench:swar / bench:shootout)
```

Or run `go` directly:

```bash
# Default pure-Go SWAR build & verification
go vet ./...
go test -race -gcflags=all=-d=checkptr -count=1 ./...

# Pure-Go hardware AVX2 build (Go 1.27.4+ amd64)
GOEXPERIMENT=simd go vet ./...
GOEXPERIMENT=simd go test -race -gcflags=all=-d=checkptr -count=1 ./...

# Cross-compilation check (100% pure Go, CGO_ENABLED=0)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=s390x go build ./...

# Fuzzing (validates universal encoding/json.Valid output invariant)
GOEXPERIMENT=simd go test -run='^$' -fuzz='^FuzzRepair$' -fuzztime=30s .
GOEXPERIMENT=simd go test -run='^$' -fuzz='^FuzzAppendRepair$' -fuzztime=30s .
GOEXPERIMENT=simd go test -run='^$' -fuzz='^FuzzValid$' -fuzztime=30s .

# 3-way official correctness shootout & benchmarks (isolated bench/ module)
cd bench
go test -v -count=1 ./...
GOEXPERIMENT=simd go test -bench=. -benchmem -count=3 -run='^$' .
```

---

## License

MIT — see [LICENSE](LICENSE).
