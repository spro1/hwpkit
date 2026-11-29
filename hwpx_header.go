package hwpkit

import (
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
)

type charFmt struct{ bold, italic, underline, strike, sup, sub bool }

type paraFmt struct {
	headType string // OUTLINE, NUMBER, BULLET, NONE
	level    int    // 0-based
}

type styleInfo struct {
	level int // heading level derived from the style name, 0 if none
}

type header struct {
	chars  map[string]*charFmt
	paras  map[string]*paraFmt
	styles map[string]styleInfo
}

func newHeader() *header {
	return &header{chars: map[string]*charFmt{}, paras: map[string]*paraFmt{}, styles: map[string]styleInfo{}}
}

var styleHeading = regexp.MustCompile(`^(?:개요|Outline|Heading) ?([1-7])$`)

func styleLevel(name string) int {
	if m := styleHeading.FindStringSubmatch(name); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	if name == "제목" || name == "Title" {
		return 1
	}
	return 0
}

// parse reads character shapes, paragraph shapes and styles from header.xml.
// Elements are matched by local name only: namespace URIs differ between
// spec editions (2011, 2016).
func (h *header) parse(d *xml.Decoder) error {
	var cf *charFmt
	var pf *paraFmt
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "charPr":
				cf = &charFmt{}
				h.chars[attr(t, "id")] = cf
			case "paraPr":
				pf = &paraFmt{headType: "NONE"}
				h.paras[attr(t, "id")] = pf
			case "style":
				lv := styleLevel(attr(t, "name"))
				if lv == 0 {
					lv = styleLevel(attr(t, "engName"))
				}
				h.styles[attr(t, "id")] = styleInfo{level: lv}
			case "heading":
				if pf != nil {
					pf.headType, pf.level = attr(t, "type"), attrInt(t, "level")
				}
			}
			if cf != nil {
				switch t.Name.Local {
				case "bold":
					cf.bold = true
				case "italic":
					cf.italic = true
				case "underline":
					cf.underline = attr(t, "type") != "" && attr(t, "type") != "NONE"
				case "strikeout":
					// Hangul writes shape="3D" on charPr without strikeout (seen in real files).
					s := attr(t, "shape")
					cf.strike = s != "" && s != "NONE" && s != "3D"
				case "supscript":
					cf.sup = true
				case "subscript":
					cf.sub = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "charPr":
				cf = nil
			case "paraPr":
				pf = nil
			}
		}
	}
}

// paragraph derives Level and List for a paragraph (design 5.4):
// outline paragraph shape, then style name, then body text.
func (h *header) paragraph(paraPrID, styleID string) (int, *ListInfo) {
	pf := h.paras[paraPrID]
	if pf != nil && pf.headType == "OUTLINE" {
		return pf.level + 1, nil
	}
	if lv := h.styles[styleID].level; lv > 0 {
		return lv, nil
	}
	if pf != nil && (pf.headType == "NUMBER" || pf.headType == "BULLET") {
		return 0, &ListInfo{Ordered: pf.headType == "NUMBER", Depth: pf.level}
	}
	return 0, nil
}
