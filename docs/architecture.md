# hwpkit architecture

English | [한국어](architecture.ko.md)

This document describes how hwpkit is put together: the packages, how a file flows from bytes to output, how each format parser works, and where the safety checks sit. For goals and phasing see [design.ko.md](design.ko.md); for the spec values confirmed on real files see [implementation.ko.md](implementation.ko.md).

## 1. Overview

```mermaid
flowchart LR
    F[file bytes<br/>io.ReaderAt] --> D{signature}
    D -->|PK\x03\x04| X[HWPX parser<br/>zip + XML tokens]
    D -->|D0 CF 11 E0| H[HWP 5.0 parser<br/>CFB + records]
    D -->|HWP Document File| E1[ErrUnsupportedVersion]
    D -->|other| E2[ErrNotHWP]
    X --> M[(Document model)]
    H --> M
    M --> MD[md.Render<br/>Markdown]
    M --> J[MarshalJSON<br/>JSON]
    M --> T[WriteText<br/>plain text]
```

Both parsers produce the same `Document` model. Renderers only see the model, never the file format, so a renderer change applies to both formats and a parser change never touches a renderer.

## 2. Packages and files

| Path | Role |
|---|---|
| `model.go` | Document model (`Document`, `Section`, `Block` types, `Run`, `Note`), plain-text output, shared paragraph helpers |
| `open.go` | `Open`, `OpenFile`, signature detection, `Limits`, errors, panic recovery, decompression `budget` |
| `json.go` | `MarshalJSON` for the model, with source ids |
| `preview.go` | `Preview`: the preview text Hangul stores (`PrvText`) |
| `hwpx_pkg.go` | HWPX package: zip entries, `content.hpf` manifest and spine, `version.xml`, image lookup |
| `hwpx_header.go` | `header.xml`: character shapes, paragraph shapes, styles → shared `header` struct |
| `hwpx_section.go` | `sectionN.xml`: recursive descent over an XML token stream |
| `cfb.go` | Read-only Compound File Binary (OLE2) reader: FAT, DIFAT, mini stream, directory tree |
| `hwp5.go` | HWP 5.0 `FileHeader`, stream inflation, record splitting, `DocInfo` → shared `header`, BinData |
| `hwp5_body.go` | `BodyText/SectionN` record tree → blocks; control characters and controls |
| `hwp5_summary.go` | Title/author/created from the `\x05HwpSummaryInformation` property set |
| `md/` | Markdown renderer (`md.go`), tables in GFM or HTML (`table.go`) |
| `cmd/hwpkit/` | CLI: `md`, `json`, `text`, `info` |

The parsers live in the root package as file groups (`hwpx_*.go`, `hwp5*.go`) rather than `internal/` packages: they construct the root model types and the root package calls them, so separate packages would create an import cycle.

## 3. Document model

```mermaid
classDiagram
    Document "1" --> "*" Section
    Section --> "*" Block : Header, Footer, Body
    Block <|-- Paragraph
    Block <|-- Table
    Block <|-- Image
    Block <|-- Equation
    Block <|-- Unknown
    Paragraph --> "*" Run
    Run --> "0..1" Note
    Note --> "*" Block
    Table --> "*" Cell : Rows
    Cell --> "*" Block
    class Paragraph { Level int; List *ListInfo }
    class Run { Text; Bold Italic Underline Strike Sup Sub; Link }
    class Cell { Row Col RowSpan ColSpan }
    class Image { Name MediaType Alt; Open() }
```

Blocks nest: table cells and notes hold blocks, so tables can contain tables. `Unknown` records a control that was not interpreted; dropping it silently would hide the fact that part of the document is missing.

### Normalization rules

Both parsers follow the same rules so that one document saved in either format yields the same model (checked by `TestHWP5MatchesHWPX`):

1. Tables, images and equations are anchored inside a paragraph in both formats. In the model they become **sibling blocks after** that paragraph.
2. A paragraph that only anchors objects (no text, no note) is dropped. Truly empty paragraphs are kept.
3. Adjacent runs with the same formatting are merged.
4. Line break → `\n` (a `\r` or `\r\n` inside text too), tab → `\t`, non-breaking and fixed-width spaces → ordinary space.
5. Automatic numbers are not synthesized.
6. Uninterpreted objects become `Unknown` with the HWPX element name (`rect`, `container`, …); HWP 5.0 shape ids are mapped to the same names.
7. Table rows are grouped by row address (`rowsByAddress`). A row with no cells of its own is kept, empty, only when rowspans from above cover it.

Rules 1–4 are implemented once in `model.go` and called by both parsers: `addRun` only collects runs, and `paraBlocks` merges them with `mergeRuns` (one `strings.Builder` pass, so many tiny runs stay linear), folds line endings and drops object-only paragraphs.

### Shared style information

Heading level and list detection need character shapes, paragraph shapes and styles. HWPX reads them from `header.xml`, HWP 5.0 from `DocInfo` records; both fill the same `header` struct keyed by id, and `header.paragraph(paraShapeID, styleID)` decides `Level` and `List`:

1. paragraph shape has an outline head → level = outline level + 1
2. else the style name matches `개요 N`, `Outline N`, `Heading N` (or `제목`/`Title`) → that level
3. else a number/bullet head → `List{Ordered, Depth}`

## 4. HWPX parser

```mermaid
flowchart TD
    Z[archive/zip] --> MT[mimetype / content.hpf<br/>is it HWPX?]
    MT --> ENC[META-INF/manifest.xml<br/>encryption-data → ErrEncrypted]
    ENC --> HPF[content.hpf<br/>metadata, manifest id→href, spine]
    HPF --> HD[header.xml → header]
    HPF --> S[sectionN.xml in spine order]
    S --> P[secParser: p → run → t / tbl / pic / equation / ctrl / drawing]
```

- Every zip entry is read through a `budgetReader` that counts the bytes actually inflated; the sizes in the zip headers are not trusted.
- XML is read with `encoding/xml` tokens, not unmarshalled into structs, so large sections stay cheap and unknown elements can be skipped with `Decoder.Skip`.
- Elements are matched by local name only: namespace URIs differ between spec editions (2011, 2016).
- `secParser` is a recursive descent with one function per element (`para`, `run`, `text`, `ctrl`, `table`, `row`, `picture`, `equation`, `drawing`, `subLists`). Every function that can recurse takes a depth and checks it against `Limits.MaxDepth`.
- Hyperlinks are `fieldBegin type="HYPERLINK"` … `fieldEnd` pairs; runs between them carry the URL.

## 5. HWP 5.0 parser

```mermaid
flowchart TD
    C[cfb.go<br/>header, FAT, DIFAT, directory, mini stream] --> FH[FileHeader<br/>version, compressed / password / distribution bits]
    FH --> DI[DocInfo stream<br/>inflate → records → header, BinData list]
    FH --> SM[HwpSummaryInformation → Meta]
    FH --> BT[BodyText/SectionN<br/>inflate → records]
    BT --> TR[h5Section: record tree by level]
    TR --> PT[PARA_TEXT decoding<br/>control characters ↔ CTRL_HEADER]
```

### CFB container

`cfb.go` reads the 512-byte header, collects FAT sectors from the header and the DIFAT chain, reads the directory and mini FAT chains, then walks the directory's red-black sibling trees iteratively into a `path → entry` map (`BodyText/Section0`, `BinData/BIN0001.png`). Streams below the cutoff (4096 bytes) come from the mini stream. Every chain walk stops after as many steps as the table has entries (loop detection) and every sector index is checked against the file size.

### Records

A stream is a sequence of records with a 32-bit header: tag (10 bits), level (10 bits), size (12 bits, `0xFFF` means a 32-bit size follows). A record's subtree is every following record with a greater level; `h5Section.end(i)` finds where it ends. Parsing walks that tree:

```
PARA_HEADER (level n)
├─ PARA_TEXT, PARA_CHAR_SHAPE, PARA_LINE_SEG  (n+1)
└─ CTRL_HEADER "tbl "                          (n+1)
   ├─ TABLE                                    (n+2)
   ├─ LIST_HEADER cell (col,row,spans)         (n+2)
   ├─ PARA_HEADER …   ← cell paragraphs at the LIST_HEADER's level
   └─ LIST_HEADER cell …
```

Notes, headers and footers (`fn  `, `en  `, `head`, `foot`) and text boxes inside drawings (`gso ` → `SHAPE_COMPONENT` → `LIST_HEADER`) use the same "list header followed by paragraphs" shape, handled by `h5Section.list`, which accepts paragraphs at the list header's level or one below.

### Paragraph text

`PARA_TEXT` is UTF-16LE. Code units below 32 are controls:

| Width | Codes | Meaning |
|---|---|---|
| 1 | 0, 10, 13, 24–31 | char controls: line break, paragraph end, hyphen, special spaces |
| 8 | 4–9, 19, 20 | inline controls: field end (4), tab (9) |
| 8 | 1–3, 11, 12, 14–18, 21–23 | extended controls: the *n*-th one owns the paragraph's *n*-th `CTRL_HEADER` |

Character shape positions (`PARA_CHAR_SHAPE`) count code units, so 8-unit controls must advance the position by 8 or every later run shifts. The decoder accumulates code units per run and flushes when formatting or the active link changes.

## 6. Renderers

- **Markdown** (`md/`): headings, lists (depth may grow by at most one level so items never become indented code), inline formatting with spaces kept outside delimiters (`<strong>`/`<em>`/`<del>` instead of `*` when punctuation at the edge touches a letter or two emphasised runs touch, where CommonMark would not see emphasis), notes inside HTML tables listed as `\[k\]` right after the table, escaping of Markdown syntax at line starts and inline, footnotes collected in order and defined at the end, images saved once per name. Tables are GFM when there are no merges and cells hold only paragraphs; otherwise HTML (or a repeated-value GFM grid with `TablesGFM`).
- **JSON** (`json.go`): the model with a `type` discriminator; body blocks get `id` `s<section>/b<index>` for use as source locations (for example RAG citations).
- **Text** (`model.go`): one line per paragraph, table rows with tab-separated cells.

## 7. Safety design

| Threat | Where it is handled |
|---|---|
| Zip bomb, deflate bomb | one atomic `budget` per document for parsing, charged for every byte inflated and every CFB sector read; a second one shared by all `Image.Open` calls of the document |
| Forged sizes and counts | record size vs remaining bytes (`parseRecords`), FAT count vs file size, sector index vs file size (`cfb.go`) |
| Sector-chain loops | a chain stops when it revisits a sector; visited set for the directory tree |
| Deep nesting | depth argument on every recursive parser function, `Limits.MaxDepth` |
| Quadratic work | runs collected then merged once per paragraph with a `strings.Builder`; no `+=` on text from the file |
| Inflated or sparse tables | per table: grid ≤ 2^20 slots and ≤ 2× the cells' own area; per render: ≤ 2^22 slots; GFM repetition ≤ max(1 MB, 4× the table text); merged cells rendered once (`md/table.go`) |
| Panics | `recover` at `Open` and `Preview`, turned into `ErrMalformed`; fuzzing runs with recovery disabled |
| Path traversal, overwrites | asset names reduced to `[A-Za-z0-9._-]`, destination checked to stay in the asset directory, files created with `O_EXCL` (an existing file is never replaced; the image takes the next free name) |
| Output injection | link scheme allow-list; `&` written as `&amp;` in Markdown link destinations (renderers decode entities there); `\r` folded into `\n` by the parsers and again by the renderer; `Unknown` ids filtered; HTML escaped in HTML tables; backtick fences sized to the content |

## 8. Testing

| Test | What it checks |
|---|---|
| `TestGolden` | hand-written HWPX trees in `testdata/` zipped in memory → `want.md`, `want.gfm.md`, `want.json`, `want.txt` |
| `TestHWP5MatchesHWPX` | the same fixtures written as HWP 5.0 by `hwp5build_test.go` (compressed and not) → identical model |
| `TestDetect`, `TestLimits`, `TestHWP5Errors`, `TestCFBCorruption`, `TestAssetNameCannotEscape` | error paths and limits |
| `md` package tests | link safety, comment escaping, Markdown escaping (`&`, `!` before links, trailing `#`), emphasis next to punctuation, list depth (also inside notes), notes in HTML tables, span blow-up timing |
| `TestRowCoveredBySpans`, `TestFieldInsideLink` | the same content in both formats: span-covered empty rows, click-here fields nested in a link |
| CLI tests | all commands, exit codes, a usage error keeps the `-o` file, asset links relative to the output |
| `security_test.go` | regressions for review findings: tiny-run time, CFB self-loop memory, sparse tables, `\r` in code spans, shared image budget, no overwrite of existing assets |
| `TestReal` | real documents outside the repository (`HWPKIT_REAL`): open, render, and find ≥95% of Hangul's own preview words in the model |
| `FuzzOpen` | both formats, including `Preview` and `Image.Open` |

## 9. Extending

- **New block kind**: add the type to `model.go`, emit it from both parsers, then handle it in `json.go`, `blockText` and `md`.
- **New control in HWP 5.0**: add a case to `h5Section.ctrl` keyed by its 4-character id; for HWPX, add a case to `secParser.run` or `ctrl`.
- **New output format**: a new package that walks `Document` like `md` does; parsers need no change.
