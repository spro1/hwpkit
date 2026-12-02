<div align="center">

# hwpkit

**Read Korean HWP and HWPX documents in pure Go and get structured Markdown, JSON or plain text.**

[![CI](https://github.com/spro1/hwpkit/actions/workflows/ci.yml/badge.svg)](https://github.com/spro1/hwpkit/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/spro1/hwpkit.svg)](https://pkg.go.dev/github.com/spro1/hwpkit)
[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![Dependencies](https://img.shields.io/badge/dependencies-0-brightgreen)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

English · [한국어](README.ko.md)

</div>

Public-sector and financial documents in Korea still travel as HWP (`.hwp`) and HWPX (`.hwpx`) files. To feed them to an LLM, a search index or a RAG pipeline you need text that keeps its **headings, tables and footnotes**, not a flat dump. hwpkit reads both formats into one document model and renders it as GitHub-flavored Markdown, JSON with source locations, or plain text. It is a single static binary: no cgo, no external converter, no Hangul installation and no network, so it also works on air-gapped servers.

```console
$ hwpkit md report.hwp -o report.md --assets ./img
```

## Contents

- [Highlights](#highlights)
- [Why hwpkit](#why-hwpkit)
- [Installation](#installation)
- [Quick start](#quick-start)
- [Example output](#example-output)
- [What is supported](#what-is-supported)
- [Safety](#safety)
- [Performance](#performance)
- [Roadmap](#roadmap)
- [Documentation](#documentation)
- [Contributing](#contributing)
- [License](#license)

## Highlights

- **Two formats, one model.** HWP 5.0 (OLE/CFB binary) and HWPX (OWPML zip). The format is detected from the file signature, not the extension. Tests check that the same content saved in either format yields the same model.
- **Structure, not just text.** Outline headings, numbered and bulleted lists, bold/italic/underline/strike, tables with merged and nested cells, images, footnotes and endnotes, headers and footers, equations, hyperlinks, and text inside text boxes and shapes.
- **Markdown that renders.** GFM tables when possible, HTML tables when cells are merged. Escaping is tuned for real Korean documents: `□ ○ ※` bullets, `「법」` brackets next to bold text, and `2026. 8.` dates that must not become lists.
- **RAG-friendly JSON.** Every body block carries a source id such as `s0/b12` (section 0, block 12).
- **Nothing silently lost.** Controls it does not interpret become `Unknown` blocks (`<!-- hwpkit: unsupported control 'rect' -->`), so you can see what was skipped.
- **Built for untrusted input.** Limits on size, decompression and nesting, loop-safe container parsing, a panic-free public API, and fuzzing in CI.
- **Zero dependencies.** Only the Go standard library, including a built-in CFB (OLE2) reader.

## Why hwpkit

As of November 2026, the options for reading HWP from Go were:

| | Language | Output | Structured model | Usable from Go without cgo or a subprocess |
|---|---|---|:-:|:-:|
| **hwpkit** | Go | Markdown, JSON, text | ✅ | ✅ |
| [hanpama/hwp](https://pkg.go.dev/github.com/hanpama/hwp) | Go | plain text (ASCII-art tables) | ❌ | ✅ |
| hwpforge, unhwp, hwp2md, openhwp | Rust | Markdown and more | ✅ | ❌ |
| python-hwpx, openhanji | Python | HWPX conversion | ✅ | ❌ |
| @ssabrojs/hwpxjs | TypeScript | Markdown, HTML | ✅ | ❌ |

hwpkit is read-only by design. If you need to *write* HWPX, the Rust projects above go much further.

## Installation

CLI:

```console
$ go install github.com/spro1/hwpkit/cmd/hwpkit@latest
```

Or download a prebuilt binary for macOS, Linux or Windows from [Releases](https://github.com/spro1/hwpkit/releases/latest).

Library:

```console
$ go get github.com/spro1/hwpkit
```

Requires Go 1.23 or newer.

## Quick start

### CLI

```console
$ hwpkit md report.hwp -o report.md --assets ./img   # Markdown, images saved next to it
$ hwpkit md report.hwpx --tables gfm                  # GFM tables even when cells are merged
$ hwpkit json report.hwpx > report.json               # document model with source ids
$ hwpkit text report.hwp                              # plain text, tables tab-separated
$ hwpkit info report.hwp
format: HWP 5.1.0.1
title: Operating procedure
sections: 1  paragraphs: 478  tables: 62  images: 53
```

| Command | Flags |
|---|---|
| `md` | `-o out`, `--assets dir` (image links are relative to `-o`), `--tables auto\|gfm`, `--header-footer` |
| `json`, `text` | `-o out` |
| `info` | |

Exit codes: `0` success, `1` the document could not be read or written, `2` usage error.

### Library

```go
package main

import (
	"errors"
	"log"
	"os"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

func main() {
	doc, err := hwpkit.OpenFile("report.hwp") // .hwp or .hwpx, detected from the signature
	if errors.Is(err, hwpkit.ErrEncrypted) {
		log.Fatal("password-protected or distribution document")
	}
	if err != nil {
		log.Fatal(err)
	}
	if err := md.Render(os.Stdout, doc, md.Options{AssetDir: "img"}); err != nil {
		log.Fatal(err)
	}
}
```

Walk the model yourself:

```go
for _, b := range doc.Blocks() {
	switch v := b.(type) {
	case *hwpkit.Paragraph: // v.Level (0 body, 1-7 outline), v.List, v.Text(), v.Runs
	case *hwpkit.Table:     // v.Rows, Cell.RowSpan / ColSpan, Cell.Blocks (tables can nest)
	case *hwpkit.Image:     // v.Name, v.MediaType, v.Open()
	case *hwpkit.Equation:  // v.Script, the Hangul equation script verbatim
	case *hwpkit.Unknown:   // v.CtrlID of a control that was not interpreted
	}
}
```

| API | Purpose |
|---|---|
| `Open(r io.ReaderAt, size int64, opts...)`, `OpenFile(path, opts...)` | parse a document |
| `WithLimits(hwpkit.Limits{...})` | tighten size, decompression and depth limits |
| `doc.Meta` | `Format` (`HWP`/`HWPX`), `Version`, `Title`, `Author`, `Created` |
| `json.Marshal(doc)` | JSON with a `type` per block and an `id` per body block |
| `doc.WriteText(w)` | plain text |
| `Preview(r, size)` | the preview text Hangul stores: instant, but only the beginning |
| `ErrNotHWP`, `ErrUnsupportedVersion`, `ErrEncrypted`, `ErrLimit`, `ErrMalformed` | errors to test with `errors.Is` |

## Example output

A heading, a footnote, bold text, a link and a captioned table become:

```markdown
# 추진 배경

각주가 달린 문장[^1]과 **굵은 글자**, [링크](https://example.com/a%20b).

| **항목** | **값** |
| --- | --- |
| a\|b | 첫째<br>둘째 |

표 1. 캡션

[^1]: 각주 내용
```

A table with a vertical merge, a horizontal merge and a table nested in a cell is written as HTML, because GFM cannot express it:

```html
<table>
<tr><td rowspan="2">세로 병합</td><td colspan="2"><b>가로 병합 &amp; 굵게</b></td></tr>
<tr><td>B</td><td><table><tr><td>안1</td><td>안2</td></tr></table></td></tr>
</table>
```

The JSON keeps the full structure, with a source id on every body block:

```json
{"type": "table", "id": "s0/b1", "rows": [[
  {"row": 0, "col": 0, "rowSpan": 1, "colSpan": 1,
   "blocks": [{"type": "paragraph", "runs": [{"text": "항목", "bold": true}]}]},
  ...
]]}
```

## What is supported

| Feature | HWP 5.0 | HWPX | Notes |
|---|:-:|:-:|---|
| Paragraphs and run formatting | ✅ | ✅ | bold, italic, underline, strike, super/subscript |
| Headings | ✅ | ✅ | from the outline level, else the style name (`개요 N`, `Outline N`, `Heading N`) |
| Numbered and bulleted lists | ✅ | ✅ | depth kept; automatic numbers are not stored as text |
| Tables, merged cells, nested tables | ✅ | ✅ | GFM, or HTML when merged |
| Images | ✅ | ✅ | `--assets` saves them; `Image.Open` gives the bytes |
| Footnotes and endnotes | ✅ | ✅ | `[^n]` |
| Headers and footers | ✅ | ✅ | `--header-footer` |
| Equations | ✅ | ✅ | script kept verbatim |
| Hyperlinks | ✅ | ✅ | safe schemes only |
| Text in text boxes and grouped shapes | ✅ | ✅ | |
| Metadata (title, author, created) | ✅ | ✅ | |
| Password-protected documents | ❌ | ❌ | `ErrEncrypted` |
| Distribution (view-only) documents | 🔜 | – | planned for v0.3 |
| HWP 3.x and older, HWPML (`.hml`) | ❌ | – | `ErrUnsupportedVersion` |
| Track changes, memos, text art | ❌ | ❌ | |
| Writing documents | ❌ | ❌ | out of scope |

<details>
<summary><b>Markdown rendering rules</b></summary>

| Element | Markdown |
|---|---|
| Outline level 1–6 / 7 | `#`–`######` / bold paragraph |
| Numbered / bulleted paragraph | `1.` / `-`, indented by depth |
| Bold / italic / strike | `**` / `*` / `~~`; `<strong>` / `<em>` / `<del>` where punctuation at the edge touches a letter (`<strong>「법」</strong>에`) |
| Table without merges | GFM table |
| Merged cells, or tables/images inside cells | HTML `<table>`, or repeated values with `--tables gfm` |
| Image | `![](path)` with `--assets`, otherwise `[이미지: name]` |
| Footnote / endnote | `[^n]` with definitions at the end; inside HTML tables `<sup>[k]</sup>` with the note right after the table |
| Equation | code span with the original script |
| Header / footer | omitted unless `--header-footer` |
| Shapes without text, other controls | `<!-- hwpkit: unsupported control 'rect' -->` |
| Links | `http`, `https`, `mailto`, `ftp` and relative only; other schemes keep the text and drop the link |

</details>

<details>
<summary><b>Known limitations</b></summary>

- Heading levels are inferred. Documents that repurpose outline styles can come out wrong.
- Automatic numbering is not stored as text in the file, so numbered paragraphs become `1.` list items.
- Leading indentation of body lines is removed in Markdown so it does not turn into code blocks. JSON and text keep it.
- The hyperlink command format and the HWP 5.0 position of table captions have not been confirmed on real files yet.
- Fields such as click-here fields keep only their text.
- `Image.Name` differs by format (HWPX `image1.png`, HWP `BIN0001.png`).

</details>

## Safety

hwpkit is meant to open files you did not create.

- Input size, total decompressed bytes (512 MB by default) and nesting depth (32) are bounded; going over returns `ErrLimit`. All image reads of one document share one allowance.
- CFB sector-chain loops, out-of-range sectors and forged sizes return `ErrMalformed`.
- Panics inside `Open` and `Preview` become `ErrMalformed`.
- Saved image names are sanitized, kept inside `--assets`, and never overwrite existing files.
- Markdown output drops unsafe link schemes, escapes HTML comments, table cells and code spans, and refuses tables whose spans would blow up the grid.
- `FuzzOpen` fuzzes both formats in CI. Findings from an adversarial review are pinned by regression tests in [`security_test.go`](security_test.go).

## Performance

Measured on Apple Silicon with real documents:

| Document | Size | Output | Time |
|---|---|---|---|
| Text-heavy HWPX (24k paragraphs, 499 tables) | 3.6 MB | 1 MB Markdown | 0.28 s |
| Image-heavy HWP (53 images) | 6.6 MB | 18 KB Markdown | 0.02 s |

## Roadmap

- [x] v0.1: HWPX, document model, Markdown, JSON and text, CLI
- [x] v0.2: HWP 5.0, model parity with HWPX, fuzzing
- [ ] v0.3: distribution documents, government bullet hierarchy (`□ ○ -`) as list depth, performance pass
- [ ] Later: fields and click-here fields, track changes, a chunking helper for RAG

## Documentation

- [Architecture](docs/architecture.md): packages, data flow, both parsers, safety design, testing
- Korean only: [design](docs/design.ko.md) and [implementation notes](docs/implementation.ko.md) (spec values confirmed on real files, decisions, review results)

## Contributing

Bug reports with a small sample document are the most useful contribution. Please share only documents you created yourself; public-sector files come with varying licenses.

```console
$ go test ./...                                           # unit, golden and parity tests
$ go test -update .                                       # rewrite golden files in testdata/*/want.*
$ HWPKIT_REAL="$HOME/docs/*.hwp*" go test -run TestReal .  # your own documents: open, render, compare with Hangul's preview
$ go test -run '^$' -fuzz FuzzOpen -fuzztime 60s .        # fuzz both formats
```

HWP 5.0 test files are built in code by the test-only writer in [`hwp5build_test.go`](hwp5build_test.go); `TestHWP5MatchesHWPX` checks that both formats produce the same model. Before sending a change, run `gofmt`, `go vet ./...` and the tests.

## License

[MIT](LICENSE). Keep the Hancom notice in [NOTICE](NOTICE) when redistributing.

### Notice

본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.

(This product was developed with reference to the HWP document file format specification published by Hancom Inc.)

The specification ("한글 문서 파일 구조 5.0", revision 1.3) requires this notice in the product's user interface, manual, help and source. hwpkit carries it in this README and README.ko.md, in `hwpkit` CLI help, in the package documentation and in [NOTICE](NOTICE). The specification itself is not redistributed here.

### Acknowledgements

- Hancom for publishing the HWP 5.0 file format specification, and the OWPML standard (KS X 6101) behind HWPX.
- [hwplib](https://github.com/neolord0/hwplib), [hwp-rs](https://github.com/hahnlee/hwp-rs), [hanpama/hwp](https://pkg.go.dev/github.com/hanpama/hwp) and the other projects above, whose work shows how much of the format can be read reliably.
