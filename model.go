// Package hwpkit reads HWPX (and, later, HWP 5.0) documents into a
// structure-preserving model that can be rendered as Markdown, JSON or text.
package hwpkit

import (
	"errors"
	"io"
	"strings"
)

// Meta holds document properties.
type Meta struct {
	Format  string `json:"format"`            // "HWPX"
	Version string `json:"version,omitempty"` // format version, e.g. "1.5"
	Title   string `json:"title,omitempty"`
	Author  string `json:"author,omitempty"`
	Created string `json:"created,omitempty"`
}

// Document is the format-independent model both parsers produce.
type Document struct {
	Meta     Meta
	Sections []*Section
}

// Section is one section of the document.
type Section struct {
	Header, Footer []Block
	Body           []Block
}

// Block is a Paragraph, *Table, *Image, *Equation or *Unknown.
type Block interface{ isBlock() }

// Paragraph is one paragraph of text.
type Paragraph struct {
	Level int       // 0 = body text, 1..7 = outline level
	List  *ListInfo // nil unless numbered or bulleted
	Runs  []Run
}

// ListInfo describes a numbered or bulleted paragraph.
type ListInfo struct {
	Ordered bool `json:"ordered"`
	Depth   int  `json:"depth"` // 0-based
}

// Run is a span of text with uniform formatting, or a note reference.
type Run struct {
	Text      string `json:"text,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Strike    bool   `json:"strike,omitempty"`
	Sup       bool   `json:"sup,omitempty"`
	Sub       bool   `json:"sub,omitempty"`
	Link      string `json:"link,omitempty"`
	Note      *Note  `json:"note,omitempty"` // non-nil: a footnote/endnote reference here; Text is empty
}

// NoteKind tells footnotes from endnotes.
type NoteKind int

const (
	Footnote NoteKind = iota
	Endnote
)

// Note is a footnote or endnote body.
type Note struct {
	Kind   NoteKind
	Blocks []Block
}

// Table is a table. Rows hold only the cells present in each row;
// cells covered by a merge are absent.
type Table struct {
	Rows    [][]*Cell
	Caption []Run
}

// Cell is a table cell. Row and Col are 0-based grid addresses.
type Cell struct {
	Row, Col, RowSpan, ColSpan int
	Blocks                     []Block
}

// Image is an embedded picture.
type Image struct {
	Name, MediaType, Alt string
	open                 func() (io.ReadCloser, error)
}

// Equation holds the Hangul equation script verbatim.
type Equation struct{ Script string }

// Unknown marks a control the parser does not interpret, so that the
// loss is visible instead of silent.
type Unknown struct{ CtrlID string }

func (*Paragraph) isBlock() {}
func (*Table) isBlock()     {}
func (*Image) isBlock()     {}
func (*Equation) isBlock()  {}
func (*Unknown) isBlock()   {}

// addRun appends r unless it is empty. Runs are merged once, in mergeRuns:
// merging here with += would cost quadratic time on many tiny runs.
func addRun(par *Paragraph, r Run) {
	if r.Text != "" || r.Note != nil {
		par.Runs = append(par.Runs, r)
	}
}

// lineEnds folds the line endings CommonMark also honours into "\n".
var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func normalizeText(s string) string { return lineEnds.Replace(s) }

// mergeRuns joins adjacent runs with the same formatting (rule 3) in linear time.
func mergeRuns(rs []Run) []Run {
	out := rs[:0]
	for i := 0; i < len(rs); {
		r := rs[i]
		j := i + 1
		if r.Note == nil {
			var b strings.Builder
			b.WriteString(r.Text)
			for ; j < len(rs) && rs[j].Note == nil && sameFmt(r, rs[j]); j++ {
				b.WriteString(rs[j].Text)
			}
			r.Text = normalizeText(b.String())
		}
		out = append(out, r)
		i = j
	}
	return out
}

func sameFmt(a, b Run) bool {
	a.Text, b.Text = "", ""
	return a == b
}

// paraBlocks finishes a parsed paragraph and returns it followed by the
// objects anchored in it (normalization rules 1 and 2): a paragraph that
// only anchors objects, with no text and no note, is dropped.
func paraBlocks(par *Paragraph, objs []Block) []Block {
	par.Runs = mergeRuns(par.Runs)
	if len(objs) > 0 && strings.TrimSpace(par.Text()) == "" {
		hasNote := false
		for _, r := range par.Runs {
			hasNote = hasNote || r.Note != nil
		}
		if !hasNote {
			return objs
		}
	}
	return append([]Block{par}, objs...)
}

// captionRuns joins the paragraphs of a caption into one run list.
func captionRuns(bs []Block) []Run {
	var out []Run
	for _, b := range bs {
		if p, ok := b.(*Paragraph); ok {
			if len(out) > 0 {
				out = append(out, Run{Text: "\n"})
			}
			out = append(out, p.Runs...)
		}
	}
	return out
}

// Blocks returns the body blocks of all sections in order.
func (d *Document) Blocks() []Block {
	var out []Block
	for _, s := range d.Sections {
		out = append(out, s.Body...)
	}
	return out
}

// HasData reports whether the image bytes are present in the file.
func (i *Image) HasData() bool { return i.open != nil }

// Open returns the original image bytes.
func (i *Image) Open() (io.ReadCloser, error) {
	if i.open == nil {
		return nil, errors.New("hwpkit: image data not available")
	}
	return i.open()
}

// Text returns the paragraph text without formatting or notes.
func (p *Paragraph) Text() string {
	var b strings.Builder
	for _, r := range p.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// Text returns the cell content as plain text, one line per block.
func (c *Cell) Text() string { return blocksText(c.Blocks) }

func blocksText(bs []Block) string {
	var lines []string
	for _, b := range bs {
		if t := blockText(b); t != "" {
			lines = append(lines, t)
		}
	}
	return strings.Join(lines, "\n")
}

func blockText(b Block) string {
	switch v := b.(type) {
	case *Paragraph:
		return v.Text()
	case *Table:
		var rows []string
		for _, row := range v.Rows {
			cells := make([]string, len(row))
			for i, c := range row {
				cells[i] = strings.NewReplacer("\n", " ", "\t", " ").Replace(c.Text())
			}
			rows = append(rows, strings.Join(cells, "\t"))
		}
		if c := runsText(v.Caption); c != "" {
			rows = append(rows, c)
		}
		return strings.Join(rows, "\n")
	case *Equation:
		return v.Script
	}
	return ""
}

func runsText(rs []Run) string {
	return (&Paragraph{Runs: rs}).Text()
}

// WriteText writes the body as plain text: one line per paragraph,
// table rows with tab-separated cells. Images and unknown controls are omitted.
func (d *Document) WriteText(w io.Writer) error {
	var b strings.Builder
	for _, blk := range d.Blocks() {
		if t := blockText(blk); t != "" {
			b.WriteString(t)
			b.WriteByte('\n')
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
