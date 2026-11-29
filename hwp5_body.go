package hwpkit

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// h5Section turns one BodyText/SectionN record list into blocks. Records
// form a tree by level: a record's subtree is every following record with
// a greater level.
type h5Section struct {
	p      *hwp5
	recs   []record
	sec    Section
	link   string // URL of the hyperlink field currently open
	fields []bool // open fields, innermost last; true for the hyperlink
}

// Drawing objects by their shape component id, named as HWPX names them
// so both formats report the same Unknown.
var shapeNames = map[string]string{
	"$rec": "rect", "$ell": "ellipse", "$arc": "arc", "$pol": "polygon", "$cur": "curve",
	"$lin": "line", "$col": "connectLine", "$con": "container", "$ole": "ole", "$pic": "pic",
}

func (s *h5Section) end(i int) int {
	l := s.recs[i].level
	j := i + 1
	for j < len(s.recs) && s.recs[j].level > l {
		j++
	}
	return j
}

func (s *h5Section) depthCheck(depth int) error {
	if depth > s.p.lim.MaxDepth {
		return fmt.Errorf("%w: nesting deeper than %d", ErrLimit, s.p.lim.MaxDepth)
	}
	return nil
}

func (s *h5Section) parse() error {
	for i := 0; i < len(s.recs); i = s.end(i) {
		if s.recs[i].tag != tagParaHeader {
			continue
		}
		bs, err := s.para(i, 1)
		if err != nil {
			return err
		}
		s.sec.Body = append(s.sec.Body, bs...)
	}
	return nil
}

func ctrlID(d []byte) string {
	if len(d) < 4 {
		return ""
	}
	return string([]byte{d[3], d[2], d[1], d[0]})
}

// Code units 1..31 inside PARA_TEXT: inline and extended controls take 8
// units, the rest take 1. Extended controls each own the next CTRL_HEADER.
func ctrlWidth(ch uint16) (width int, extended bool) {
	switch ch {
	case 4, 5, 6, 7, 8, 9, 19, 20:
		return 8, false
	case 1, 2, 3, 11, 12, 14, 15, 16, 17, 18, 21, 22, 23:
		return 8, true
	}
	return 1, false
}

func (s *h5Section) para(i, depth int) ([]Block, error) {
	if err := s.depthCheck(depth); err != nil {
		return nil, err
	}
	d := s.recs[i].data
	var paraShape, style int
	if len(d) >= 11 {
		paraShape, style = int(le.Uint16(d[8:])), int(d[10])
	}
	lv, list := s.p.h.paragraph(strconv.Itoa(paraShape), strconv.Itoa(style))
	par := &Paragraph{Level: lv, List: list}
	outer, outerFields := s.link, s.fields // a paragraph inside a cell must not end the outer link
	s.link, s.fields = "", nil
	defer func() { s.link, s.fields = outer, outerFields }()

	var text []byte
	var shapes [][2]uint32 // (position, char shape id)
	var ctrls []int
	for j, e := i+1, s.end(i); j < e; j = s.end(j) {
		switch r := s.recs[j]; r.tag {
		case tagParaText:
			text = r.data
		case tagParaCharShape:
			for k := 0; k+8 <= len(r.data); k += 8 {
				shapes = append(shapes, [2]uint32{le.Uint32(r.data[k:]), le.Uint32(r.data[k+4:])})
			}
		case tagCtrlHeader:
			ctrls = append(ctrls, j)
		}
	}
	sort.SliceStable(shapes, func(a, b int) bool { return shapes[a][0] < shapes[b][0] })

	var objs []Block
	var buf []uint16
	var cur Run
	flush := func() {
		if len(buf) > 0 {
			r := cur
			r.Text = string(utf16.Decode(buf))
			addRun(par, r)
			buf = buf[:0]
		}
	}
	nextCtrl, k := 0, 0
	cf := &charFmt{}
	n := len(text) / 2
	for pos := 0; pos < n; {
		for k < len(shapes) && int64(shapes[k][0]) <= int64(pos) {
			if c := s.p.h.chars[strconv.Itoa(int(shapes[k][1]))]; c != nil {
				cf = c
			} else {
				cf = &charFmt{}
			}
			k++
		}
		f := Run{Bold: cf.bold, Italic: cf.italic, Underline: cf.underline, Strike: cf.strike, Sup: cf.sup, Sub: cf.sub, Link: s.link}
		if f != cur {
			flush()
			cur = f
		}
		ch := le.Uint16(text[2*pos:])
		if ch >= 32 {
			buf = append(buf, ch)
			pos++
			continue
		}
		w, ext := ctrlWidth(ch)
		pos += w
		switch {
		case ch == 10:
			buf = append(buf, '\n')
		case ch == 9:
			buf = append(buf, '\t')
		case ch == 30 || ch == 31:
			buf = append(buf, ' ')
		case ch == 24:
			buf = append(buf, '-')
		case ch == 4: // field end: closes the innermost field
			flush()
			if n := len(s.fields); n == 0 || s.fields[n-1] {
				s.link = ""
			}
			if n := len(s.fields); n > 0 {
				s.fields = s.fields[:n-1]
			}
		case ext:
			flush()
			if nextCtrl < len(ctrls) {
				if err := s.ctrl(ctrls[nextCtrl], depth, par, &objs); err != nil {
					return nil, err
				}
			}
			nextCtrl++
		}
	}
	flush()
	return paraBlocks(par, objs), nil
}

func (s *h5Section) ctrl(j, depth int, par *Paragraph, objs *[]Block) error {
	d := s.recs[j].data
	id := ctrlID(d)
	switch id {
	case "tbl ":
		t, err := s.table(j, depth+1)
		if err != nil {
			return err
		}
		*objs = append(*objs, t)
	case "gso ":
		bs, err := s.shape(j, depth+1)
		if err != nil {
			return err
		}
		*objs = append(*objs, bs...)
	case "eqed":
		eq := &Equation{}
		if k := s.child(j, tagEqEdit); k >= 0 && len(s.recs[k].data) > 4 {
			eq.Script, _ = wstr(s.recs[k].data[4:])
			eq.Script = normalizeText(strings.TrimSpace(eq.Script))
		}
		*objs = append(*objs, eq)
	case "fn  ", "en  ":
		bs, err := s.listOf(j, depth+1)
		if err != nil {
			return err
		}
		trimNoteStart(bs)
		kind := Footnote
		if id == "en  " {
			kind = Endnote
		}
		addRun(par, Run{Note: &Note{Kind: kind, Blocks: bs}})
	case "head", "foot":
		bs, err := s.listOf(j, depth+1)
		if err != nil {
			return err
		}
		if id == "head" {
			s.sec.Header = append(s.sec.Header, bs...)
		} else {
			s.sec.Footer = append(s.sec.Footer, bs...)
		}
	case "%hlk":
		if len(d) > 9 {
			cmd, _ := wstr(d[9:])
			s.link = linkFromCommand(cmd)
		}
		s.fields = append(s.fields, true)
	case "tcps":
		*objs = append(*objs, &Unknown{CtrlID: "compose"})
	case "tdut":
		*objs = append(*objs, &Unknown{CtrlID: "dutmal"})
	}
	// secd, cold, atno, nwno, pgct, pghd, bokm: layout only
	if id != "%hlk" && strings.HasPrefix(id, "%") {
		s.fields = append(s.fields, false) // other fields (click-here, date …): text only
	}
	return nil
}

// child returns the first record with tag in j's subtree, or -1.
func (s *h5Section) child(j, tag int) int {
	for k, e := j+1, s.end(j); k < e; k++ {
		if s.recs[k].tag == tag {
			return k
		}
	}
	return -1
}

// listOf reads the paragraph list of a note, header or footer control.
func (s *h5Section) listOf(j, depth int) ([]Block, error) {
	k := s.child(j, tagListHeader)
	if k < 0 {
		return nil, nil
	}
	bs, _, err := s.list(k, depth)
	return bs, err
}

// list reads the paragraphs that belong to the LIST_HEADER at k and returns
// the index after them. Paragraphs follow at the header's level or one
// below it; files differ, so both are accepted.
func (s *h5Section) list(k, depth int) ([]Block, int, error) {
	if err := s.depthCheck(depth); err != nil {
		return nil, 0, err
	}
	want := -1
	if d := s.recs[k].data; len(d) >= 2 {
		want = int(int16(le.Uint16(d)))
	}
	l := s.recs[k].level
	var out []Block
	i := k + 1
	for got := 0; i < len(s.recs) && (want <= 0 || got < want); got++ {
		r := s.recs[i]
		if r.tag != tagParaHeader || (r.level != l && r.level != l+1) {
			break
		}
		bs, err := s.para(i, depth+1)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, bs...)
		i = s.end(i)
	}
	return out, i, nil
}

func (s *h5Section) table(j, depth int) (*Table, error) {
	if err := s.depthCheck(depth); err != nil {
		return nil, err
	}
	t := &Table{}
	var cells []*Cell
	seenTable := false
	l := s.recs[j].level + 1
	for k, e := j+1, s.end(j); k < e; {
		r := s.recs[k]
		if r.level != l {
			k++
			continue
		}
		switch r.tag {
		case tagTable:
			seenTable = true
			k = s.end(k)
		case tagListHeader:
			bs, next, err := s.list(k, depth+1)
			if err != nil {
				return nil, err
			}
			if !seenTable {
				t.Caption = captionRuns(bs)
			} else {
				c := &Cell{RowSpan: 1, ColSpan: 1, Blocks: bs}
				if d := r.data; len(d) >= 16 {
					c.Col, c.Row = int(le.Uint16(d[8:])), int(le.Uint16(d[10:]))
					c.ColSpan, c.RowSpan = max(1, int(le.Uint16(d[12:]))), max(1, int(le.Uint16(d[14:])))
				}
				cells = append(cells, c)
			}
			k = max(next, k+1)
		default:
			k = s.end(k)
		}
	}
	t.Rows = rowsByAddress(cells)
	return t, nil
}

// shape returns the text boxes and pictures inside a drawing object
// (containers nest shapes), or Unknown when it holds neither.
func (s *h5Section) shape(j, depth int) ([]Block, error) {
	if err := s.depthCheck(depth); err != nil {
		return nil, err
	}
	k := s.child(j, tagShapeComponent)
	if k < 0 {
		return []Block{&Unknown{CtrlID: "gso "}}, nil
	}
	var out []Block
	for i, e := k+1, s.end(j); i < e; {
		switch r := s.recs[i]; r.tag {
		case tagListHeader:
			bs, next, err := s.list(i, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, bs...)
			i = max(next, i+1)
		case tagPicture:
			if len(r.data) >= 73 {
				out = append(out, s.p.image(int(le.Uint16(r.data[71:]))))
			}
			i++
		default:
			i++
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	id := ctrlID(s.recs[k].data)
	if name, ok := shapeNames[id]; ok {
		return []Block{&Unknown{CtrlID: name}}, nil
	}
	return []Block{&Unknown{CtrlID: strings.TrimSpace(id)}}, nil
}

// linkFromCommand extracts the URL from a hyperlink field command.
// shortcut: format "url;…" with "\:" escapes is assumed from memory, not seen in a real file; verify on one.
func linkFromCommand(cmd string) string {
	cmd = strings.ReplaceAll(cmd, `\:`, ":")
	if i := strings.IndexByte(cmd, ';'); i >= 0 {
		cmd = cmd[:i]
	}
	return strings.TrimSpace(cmd)
}
