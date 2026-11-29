package hwpkit

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// secParser reads one Contents/sectionN.xml with a token stream, one
// function per element. Unknown elements are skipped or marked Unknown.
type secParser struct {
	pkg  *hwpxPkg
	h    *header
	d    *xml.Decoder
	sec  Section
	link string // URL of the hyperlink field currently open, if any
}

// Children of hp:run that carry only layout and are dropped silently.
var silentRunChildren = map[string]bool{
	"secPr": true, "linesegarray": true, "markpenBegin": true, "markpenEnd": true,
	"titleMark": true, "hiddenComment": true,
}

func (p *secParser) parse(d *xml.Decoder) error {
	p.d = d
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "p" {
			bs, err := p.para(se, 1)
			if err != nil {
				return err
			}
			p.sec.Body = append(p.sec.Body, bs...)
		}
	}
}

// Drawing objects; their text boxes (drawText) and nested pictures are read.
var drawings = map[string]bool{
	"rect": true, "ellipse": true, "arc": true, "polygon": true, "curve": true,
	"line": true, "connectLine": true, "container": true,
}

// drawing returns the text-box paragraphs and pictures inside a drawing
// object, descending into containers.
func (p *secParser) drawing(depth int) ([]Block, error) {
	if err := p.depthCheck(depth); err != nil {
		return nil, err
	}
	var out []Block
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return out, nil
		}
		var bs []Block
		switch name := c.Name.Local; {
		case name == "drawText":
			bs, err = p.subLists(depth + 1)
		case name == "pic":
			var b Block
			b, err = p.picture()
			bs = []Block{b}
		case drawings[name]:
			bs, err = p.drawing(depth + 1)
		default:
			err = p.d.Skip()
		}
		if err != nil {
			return nil, err
		}
		out = append(out, bs...)
	}
}

func (p *secParser) depthCheck(depth int) error {
	if depth > p.pkg.lim.MaxDepth {
		return fmt.Errorf("%w: nesting deeper than %d", ErrLimit, p.pkg.lim.MaxDepth)
	}
	return nil
}

// next returns the next start element among the current element's children,
// or nil at its end. Character data is ignored.
func (p *secParser) next() (*xml.StartElement, error) {
	for {
		tok, err := p.d.Token()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return &t, nil
		case xml.EndElement:
			return nil, nil
		}
	}
}

// para parses hp:p and returns the paragraph followed by the objects
// (tables, images, equations) anchored in it, as sibling blocks.
func (p *secParser) para(se xml.StartElement, depth int) ([]Block, error) {
	if err := p.depthCheck(depth); err != nil {
		return nil, err
	}
	lv, list := p.h.paragraph(attr(se, "paraPrIDRef"), attr(se, "styleIDRef"))
	par := &Paragraph{Level: lv, List: list}
	outer := p.link // a paragraph inside a cell must not end the outer link
	p.link = ""
	defer func() { p.link = outer }()
	var objs []Block
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			break
		}
		if c.Name.Local != "run" {
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.run(*c, depth, par, &objs); err != nil {
			return nil, err
		}
	}
	// shortcut: a field spanning paragraphs links only its first paragraph; rare in practice
	return paraBlocks(par, objs), nil
}

func (p *secParser) run(se xml.StartElement, depth int, par *Paragraph, objs *[]Block) error {
	cf := p.h.chars[attr(se, "charPrIDRef")]
	if cf == nil {
		cf = &charFmt{}
	}
	for {
		c, err := p.next()
		if err != nil {
			return err
		}
		if c == nil {
			return nil
		}
		name := c.Name.Local
		switch {
		case name == "t":
			s, err := p.text()
			if err != nil {
				return err
			}
			addRun(par, Run{Text: s, Bold: cf.bold, Italic: cf.italic, Underline: cf.underline,
				Strike: cf.strike, Sup: cf.sup, Sub: cf.sub, Link: p.link})
		case name == "tbl":
			t, err := p.table(depth + 1)
			if err != nil {
				return err
			}
			*objs = append(*objs, t)
		case name == "pic":
			img, err := p.picture()
			if err != nil {
				return err
			}
			*objs = append(*objs, img)
		case name == "equation":
			eq, err := p.equation()
			if err != nil {
				return err
			}
			*objs = append(*objs, eq)
		case name == "ctrl":
			if err := p.ctrl(depth, par); err != nil {
				return err
			}
		case drawings[name]:
			bs, err := p.drawing(depth + 1)
			if err != nil {
				return err
			}
			if len(bs) == 0 {
				bs = []Block{&Unknown{CtrlID: name}}
			}
			*objs = append(*objs, bs...)
		case silentRunChildren[name]:
			if err := p.d.Skip(); err != nil {
				return err
			}
		default:
			*objs = append(*objs, &Unknown{CtrlID: name})
			if err := p.d.Skip(); err != nil {
				return err
			}
		}
	}
}

// addRun appends r, merging it into the previous run when formatting matches (rule 3).
func addRun(par *Paragraph, r Run) {
	if r.Text == "" && r.Note == nil {
		return
	}
	if n := len(par.Runs); n > 0 && r.Note == nil {
		last := &par.Runs[n-1]
		if last.Note == nil && sameFmt(*last, r) {
			last.Text += r.Text
			return
		}
	}
	par.Runs = append(par.Runs, r)
}

func sameFmt(a, b Run) bool {
	a.Text, b.Text = "", ""
	return a == b
}

// text reads hp:t: character data plus inline elements (rule 4).
func (p *secParser) text() (string, error) {
	var b strings.Builder
	for {
		tok, err := p.d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			switch t.Name.Local {
			case "lineBreak":
				b.WriteByte('\n')
			case "tab":
				b.WriteByte('\t')
			case "nbSpace", "fwSpace":
				b.WriteByte(' ')
			}
			if err := p.d.Skip(); err != nil {
				return "", err
			}
		case xml.EndElement:
			return b.String(), nil
		}
	}
}

func (p *secParser) ctrl(depth int, par *Paragraph) error {
	for {
		c, err := p.next()
		if err != nil {
			return err
		}
		if c == nil {
			return nil
		}
		switch c.Name.Local {
		case "footNote", "endNote":
			kind := Footnote
			if c.Name.Local == "endNote" {
				kind = Endnote
			}
			bs, err := p.subLists(depth + 1)
			if err != nil {
				return err
			}
			trimNoteStart(bs)
			addRun(par, Run{Note: &Note{Kind: kind, Blocks: bs}})
		case "header", "footer":
			bs, err := p.subLists(depth + 1)
			if err != nil {
				return err
			}
			if c.Name.Local == "header" {
				p.sec.Header = append(p.sec.Header, bs...)
			} else {
				p.sec.Footer = append(p.sec.Footer, bs...)
			}
		case "fieldBegin":
			if attr(*c, "type") == "HYPERLINK" {
				url, err := p.hyperlink()
				if err != nil {
					return err
				}
				p.link = url
			} else if err := p.d.Skip(); err != nil {
				return err
			}
		case "fieldEnd":
			p.link = ""
			if err := p.d.Skip(); err != nil {
				return err
			}
		default: // colPr, pageNum, autoNum, newNum, pageHiding, bookmark ...
			if err := p.d.Skip(); err != nil {
				return err
			}
		}
	}
}

// trimNoteStart drops the space Hangul puts after the note number.
func trimNoteStart(bs []Block) {
	if len(bs) == 0 {
		return
	}
	if par, ok := bs[0].(*Paragraph); ok && len(par.Runs) > 0 {
		par.Runs[0].Text = strings.TrimLeft(par.Runs[0].Text, " ")
		if par.Runs[0].Text == "" && par.Runs[0].Note == nil {
			par.Runs = par.Runs[1:]
		}
	}
}

// hyperlink reads the URL from fieldBegin's "Command" parameter.
func (p *secParser) hyperlink() (string, error) {
	var cmd string
	inCmd := false
	for depth := 1; depth > 0; {
		tok, err := p.d.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			inCmd = t.Name.Local == "stringParam" && attr(t, "name") == "Command"
		case xml.EndElement:
			depth--
			inCmd = false
		case xml.CharData:
			if inCmd {
				cmd += string(t)
			}
		}
	}
	return linkFromCommand(cmd), nil
}

// subLists collects the paragraphs of every hp:subList under the current element.
func (p *secParser) subLists(depth int) ([]Block, error) {
	if err := p.depthCheck(depth); err != nil {
		return nil, err
	}
	var out []Block
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return out, nil
		}
		if c.Name.Local != "subList" {
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		bs, err := p.paras(depth)
		if err != nil {
			return nil, err
		}
		out = append(out, bs...)
	}
}

// paras reads the hp:p children of the current element.
func (p *secParser) paras(depth int) ([]Block, error) {
	var out []Block
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return out, nil
		}
		if c.Name.Local != "p" {
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		bs, err := p.para(*c, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, bs...)
	}
}

func (p *secParser) table(depth int) (*Table, error) {
	if err := p.depthCheck(depth); err != nil {
		return nil, err
	}
	t := &Table{}
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return t, nil
		}
		switch c.Name.Local {
		case "caption":
			bs, err := p.subLists(depth + 1)
			if err != nil {
				return nil, err
			}
			t.Caption = captionRuns(bs)
		case "tr":
			row, err := p.row(depth)
			if err != nil {
				return nil, err
			}
			t.Rows = append(t.Rows, row)
		default:
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
		}
	}
}

func (p *secParser) row(depth int) ([]*Cell, error) {
	var row []*Cell
	for {
		c, err := p.next()
		if err != nil {
			return nil, err
		}
		if c == nil {
			return row, nil
		}
		if c.Name.Local != "tc" {
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
			continue
		}
		cell := &Cell{RowSpan: 1, ColSpan: 1}
		for {
			e, err := p.next()
			if err != nil {
				return nil, err
			}
			if e == nil {
				break
			}
			switch e.Name.Local {
			case "subList":
				bs, err := p.paras(depth + 1)
				if err != nil {
					return nil, err
				}
				cell.Blocks = append(cell.Blocks, bs...)
				continue
			case "cellAddr":
				cell.Row, cell.Col = attrInt(*e, "rowAddr"), attrInt(*e, "colAddr")
			case "cellSpan":
				cell.RowSpan, cell.ColSpan = max(1, attrInt(*e, "rowSpan")), max(1, attrInt(*e, "colSpan"))
			}
			if err := p.d.Skip(); err != nil {
				return nil, err
			}
		}
		row = append(row, cell)
	}
}

func (p *secParser) picture() (Block, error) {
	var ref string
	for depth := 1; depth > 0; {
		tok, err := p.d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "img" {
				ref = attr(t, "binaryItemIDRef")
			}
		case xml.EndElement:
			depth--
		}
	}
	if img := p.pkg.image(ref); img != nil {
		return img, nil
	}
	return &Image{Name: ref}, nil
}

func (p *secParser) equation() (*Equation, error) {
	eq := &Equation{}
	inScript := false
	for depth := 1; depth > 0; {
		tok, err := p.d.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			inScript = t.Name.Local == "script"
		case xml.EndElement:
			depth--
			inScript = false
		case xml.CharData:
			if inScript {
				eq.Script += string(t)
			}
		}
	}
	eq.Script = strings.TrimSpace(eq.Script)
	return eq, nil
}
