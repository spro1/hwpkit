# hwpkit

English | [한국어](README.ko.md)

A pure Go library and CLI that reads HWP 5.0 (`.hwp`) and HWPX (`.hwpx`) documents, the formats of the Hangul word processor, and converts them to Markdown, JSON or plain text while keeping their structure. No cgo and no third-party dependencies; even the OLE/CFB container reader is built in.

Status v0.2: both formats are read into one document model. HWP 3.x and older return `ErrUnsupportedVersion`; password-protected and distribution documents return `ErrEncrypted`.

## CLI

```console
$ go install github.com/spro1/hwpkit/cmd/hwpkit@latest   # private repo: set GOPRIVATE=github.com/spro1/*
$ hwpkit md report.hwp -o report.md --assets ./img
$ hwpkit md report.hwpx --tables gfm      # merged tables as GFM too (values repeated)
$ hwpkit json report.hwpx > report.json
$ hwpkit text report.hwpx
$ hwpkit info report.hwp
format: HWP 5.1.0.1
title: Operating procedure
sections: 1  paragraphs: 478  tables: 62  images: 53
```

Exit codes: 0 success, 1 the document could not be read or written, 2 usage error.

## Library

```go
doc, err := hwpkit.OpenFile("report.hwp") // format detected from the signature, not the extension
if errors.Is(err, hwpkit.ErrEncrypted) { ... }

md.Render(os.Stdout, doc, md.Options{AssetDir: "img"})
json.NewEncoder(os.Stdout).Encode(doc) // every body block carries a source id such as "s0/b12"
doc.WriteText(os.Stdout)
doc.Meta // Format "HWP"/"HWPX", Version, Title, Author, Created

text, err := hwpkit.Preview(r, size) // preview text stored by Hangul: fast, but only the beginning

for _, b := range doc.Blocks() {
    switch v := b.(type) {
    case *hwpkit.Paragraph: // v.Level, v.List, v.Text(), v.Runs (Run.Note = footnote/endnote)
    case *hwpkit.Table:     // v.Rows, Cell.RowSpan/ColSpan, Cell.Blocks
    case *hwpkit.Image:     // v.Open()
    case *hwpkit.Equation:  // v.Script (Hangul equation script, verbatim)
    case *hwpkit.Unknown:   // a control not interpreted; kept so the loss is visible
    }
}
```

`hwpkit.Open(r io.ReaderAt, size int64, opts...)` is the general entry point; `WithLimits` tightens the resource limits.

## Markdown output

| Element | Markdown |
|---|---|
| Outline level 1–6 / 7 | `#`–`######` / bold paragraph |
| Numbered / bulleted paragraph | `1.` / `-`, indented by depth |
| Table without merges | GFM table |
| Merged cells, or tables/images inside cells | HTML `<table>` (`--tables gfm` repeats values instead) |
| Image | saved and linked as `![](path)` with `--assets` (links relative to the `-o` file), otherwise `[이미지: name]` |
| Bold / italic / strikethrough | `**` / `*` / `~~`; `<strong>` / `<em>` / `<del>` where punctuation at the edge touches a letter (`<strong>「법」</strong>에`) |
| Footnote / endnote | `[^n]` with definitions at the end; inside HTML tables `<sup>[k]</sup>` with the note listed right after the table |
| Equation | code span with the original script |
| Header / footer | omitted by default, `--header-footer` includes them |
| Text inside text boxes and shapes | regular paragraphs (also inside grouped shapes) |
| Shapes without text, other controls | `<!-- hwpkit: unsupported control 'rect' -->` |
| Links | only `http`, `https`, `mailto`, `ftp` and relative links; others such as `javascript:` keep the text and drop the link |

## Known limitations

- Heading levels are inferred: the outline level of the paragraph shape if set, otherwise the style name (`개요 N`, `Outline N`, `Heading N`, `제목`). Documents that repurpose outline styles can come out wrong.
- Automatic numbering (outline and paragraph numbers) is not stored as text, so it is not emitted; numbered paragraphs become `1.` list items.
- Leading indentation of body lines is removed in Markdown so it does not turn into code blocks (JSON and text keep it).
- The hyperlink command format and the HWP 5.0 record position of table captions have not been confirmed against real files.
- Password-protected and distribution documents are refused with `ErrEncrypted` (decrypting distribution documents is planned for v0.3).
- Fields (such as click-here fields) keep only their text. Track changes, memos and text art are not read.
- `Image.Name` differs by format (HWPX `image1.png`, HWP `BIN0001.png`).

## Safety

hwpkit is meant to open untrusted files.

- Input size, total decompressed bytes (`Limits.MaxDecompressed`, 512 MB by default) and nesting depth (32) are bounded; exceeding them returns `ErrLimit`.
- CFB sector-chain loops, out-of-range sectors and forged sizes return `ErrMalformed`; record sizes are checked against the remaining stream.
- Panics inside `Open` and `Preview` are converted to `ErrMalformed`.
- Image file names are sanitized and never written outside `--assets`; existing files there are never overwritten. All image reads of one document share one decompression allowance.
- Markdown output drops unsafe link schemes and escapes HTML comments, table cells and code spans; tables with inflated spans are emitted as HTML without building a grid.
- `go test -fuzz FuzzOpen` fuzzes both formats together.

## Documentation

- [Architecture](docs/architecture.md): packages, data flow, how both parsers work, safety design
- Korean only: [design](docs/design.ko.md) (goals, non-goals, prior art, phases) and [implementation notes](docs/implementation.ko.md) (spec values confirmed on real files, decisions and changes)

## Development

```console
$ go test ./...
$ go test -update .                     # rewrite golden files (testdata/*/want.*)
$ HWPKIT_REAL="$HOME/docs/*.hwp*" go test -run TestReal .   # real documents: open + ≥95% of preview words found
$ go test -run '^$' -fuzz FuzzOpen -fuzztime 60s .
```

HWP 5.0 test files are generated in code by the test-only writer in `hwp5build_test.go`. `TestHWP5MatchesHWPX` checks that the same content saved as `.hwp` and `.hwpx` yields the same model.

Only self-made documents belong in `testdata/real/`. Public-sector documents carry varying licenses and are kept out of the repository (`.gitignore`).

## License

[MIT](LICENSE). See [NOTICE](NOTICE) for the Hancom specification notice, which must be kept in redistributions.

## Notice

본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.

(This product was developed with reference to the HWP document file format specification published by Hancom Inc.)

The specification ("한글 문서 파일 구조 5.0", revision 1.3) requires this notice in the product's user interface, manual, help and source. hwpkit carries it in this README and README.ko.md, in `hwpkit` CLI help, in the package documentation (`model.go`) and in [NOTICE](NOTICE). The specification itself is not redistributed here.
