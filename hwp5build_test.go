package hwpkit

// Test-only writer for minimal HWP 5.0 files: a CFB container (with mini
// stream) holding hand-built records. Exported names are used by the
// external test package.

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// BuildCFB writes a version-3 compound file. Streams under 4096 bytes go
// to the mini stream, as real files do. Paths use "/" for storages.
func BuildCFB(streams map[string][]byte) []byte {
	const ss = 512
	var sectors [][]byte
	fat := []uint32{0xFFFFFFFD} // sector 0 is the only FAT sector
	sectors = append(sectors, nil)
	alloc := func(data []byte) uint32 {
		if len(data) == 0 {
			return cfbEndOfChain
		}
		start := uint32(len(sectors))
		for off := 0; off < len(data); off += ss {
			chunk := make([]byte, ss)
			copy(chunk, data[off:])
			sectors = append(sectors, chunk)
			fat = append(fat, uint32(len(sectors)))
		}
		fat[len(fat)-1] = cfbEndOfChain
		return start
	}

	type ent struct {
		name     string
		typ      byte
		start    uint32
		size     int
		children []int
	}
	ents := []*ent{{name: "Root Entry", typ: 5}}
	dirs := map[string]int{"": 0}
	var mini []byte
	var miniFat []uint32
	names := make([]string, 0, len(streams))
	for n := range streams {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, path := range names {
		parent := 0
		parts := strings.Split(path, "/")
		for i, p := range parts[:len(parts)-1] {
			key := strings.Join(parts[:i+1], "/")
			id, ok := dirs[key]
			if !ok {
				id = len(ents)
				ents = append(ents, &ent{name: p, typ: 1})
				dirs[key] = id
				ents[parent].children = append(ents[parent].children, id)
			}
			parent = id
		}
		data := streams[path]
		e := &ent{name: parts[len(parts)-1], typ: 2, size: len(data), start: cfbEndOfChain}
		if len(data) < 4096 {
			if len(data) > 0 {
				e.start = uint32(len(mini) / 64)
				for off := 0; off < len(data); off += 64 {
					chunk := make([]byte, 64)
					copy(chunk, data[off:])
					mini = append(mini, chunk...)
					miniFat = append(miniFat, uint32(len(mini)/64))
				}
				miniFat[len(miniFat)-1] = cfbEndOfChain
			}
		} else {
			e.start = alloc(data)
		}
		ents[parent].children = append(ents[parent].children, len(ents))
		ents = append(ents, e)
	}
	mf := make([]byte, 4*len(miniFat))
	for i, v := range miniFat {
		binary.LittleEndian.PutUint32(mf[4*i:], v)
	}
	miniFatStart := alloc(mf)
	ents[0].start, ents[0].size = alloc(mini), len(mini)

	dir := make([]byte, 128*len(ents))
	for i, e := range ents {
		b := dir[128*i:]
		u := utf16.Encode([]rune(e.name))
		for j, c := range u {
			binary.LittleEndian.PutUint16(b[2*j:], c)
		}
		binary.LittleEndian.PutUint16(b[64:], uint16(2*len(u)+2))
		b[66], b[67] = e.typ, 1
		binary.LittleEndian.PutUint32(b[116:], e.start)
		binary.LittleEndian.PutUint32(b[120:], uint32(e.size))
		for _, off := range []int{68, 72, 76} {
			binary.LittleEndian.PutUint32(b[off:], 0xFFFFFFFF)
		}
	}
	for i, e := range ents {
		b := dir[128*i:]
		// children as a chain of right siblings
		if len(e.children) > 0 {
			binary.LittleEndian.PutUint32(b[76:], uint32(e.children[0]))
			for k := 0; k+1 < len(e.children); k++ {
				binary.LittleEndian.PutUint32(dir[128*e.children[k]+72:], uint32(e.children[k+1]))
			}
		}
	}
	dirStart := alloc(dir)

	if len(fat) > ss/4 {
		panic("BuildCFB: test file too large for one FAT sector")
	}
	f := make([]byte, ss)
	for i := range f {
		f[i] = 0xFF
	}
	for i, v := range fat {
		binary.LittleEndian.PutUint32(f[4*i:], v)
	}
	sectors[0] = f

	h := make([]byte, ss)
	copy(h, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	le := binary.LittleEndian
	le.PutUint16(h[0x18:], 0x3E)
	le.PutUint16(h[0x1A:], 3)
	le.PutUint16(h[0x1C:], 0xFFFE)
	le.PutUint16(h[0x1E:], 9)
	le.PutUint16(h[0x20:], 6)
	le.PutUint32(h[0x2C:], 1)
	le.PutUint32(h[0x30:], dirStart)
	le.PutUint32(h[0x38:], 4096)
	le.PutUint32(h[0x3C:], miniFatStart)
	le.PutUint32(h[0x40:], uint32((len(mf)+ss-1)/ss))
	le.PutUint32(h[0x44:], cfbEndOfChain)
	for i := 0; i < 109; i++ {
		le.PutUint32(h[0x4C+4*i:], 0xFFFFFFFF)
	}
	le.PutUint32(h[0x4C:], 0)
	out := bytes.NewBuffer(h)
	for _, s := range sectors {
		out.Write(s)
	}
	return out.Bytes()
}

// H5 describes an HWP 5.0 document to build.
type H5 struct {
	Props    uint32 // FileHeader properties; bit 0 compresses DocInfo and sections
	DocInfo  []byte
	Sections [][]byte
	Bins     map[string][]byte // BinData stream name -> bytes (stored as given)
}

func (h H5) Bytes() []byte {
	fh := make([]byte, 256)
	copy(fh, "HWP Document File")
	binary.LittleEndian.PutUint32(fh[32:], 0x05010001)
	binary.LittleEndian.PutUint32(fh[36:], h.Props)
	pack := func(b []byte) []byte {
		if h.Props&hwpCompressed == 0 {
			return b
		}
		var buf bytes.Buffer
		w, _ := flate.NewWriter(&buf, flate.BestCompression)
		w.Write(b)
		w.Close()
		return buf.Bytes()
	}
	s := map[string][]byte{"FileHeader": fh, "DocInfo": pack(h.DocInfo)}
	for i, sec := range h.Sections {
		s["BodyText/Section"+strconv.Itoa(i)] = pack(sec)
	}
	for name, b := range h.Bins {
		s["BinData/"+name] = pack(b)
	}
	return BuildCFB(s)
}

// Rec encodes one record.
func Rec(tag, level int, data []byte) []byte {
	var b []byte
	if len(data) >= 0xFFF {
		b = binary.LittleEndian.AppendUint32(b, uint32(tag)|uint32(level)<<10|0xFFF<<20)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	} else {
		b = binary.LittleEndian.AppendUint32(b, uint32(tag)|uint32(level)<<10|uint32(len(data))<<20)
	}
	return append(b, data...)
}

// WStr encodes a WORD-length UTF-16 string.
func WStr(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := binary.LittleEndian.AppendUint16(nil, uint16(len(u)))
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// T returns the code units of plain text.
func T(s string) []uint16 { return utf16.Encode([]rune(s)) }

// Ctl returns an 8-unit control character: code, 4-char id, padding, code.
func Ctl(code uint16, id string) []uint16 {
	u := []uint16{code, 0, 0, 0, 0, 0, 0, code}
	if len(id) == 4 {
		v := uint32(id[0])<<24 | uint32(id[1])<<16 | uint32(id[2])<<8 | uint32(id[3])
		u[1], u[2] = uint16(v), uint16(v>>16)
	}
	return u
}

// CtrlHeader encodes a CTRL_HEADER for id with extra data appended.
func CtrlHeader(level int, id string, extra []byte) []byte {
	v := uint32(id[0])<<24 | uint32(id[1])<<16 | uint32(id[2])<<8 | uint32(id[3])
	return Rec(tagCtrlHeader, level, append(binary.LittleEndian.AppendUint32(nil, v), extra...))
}

// Span is a char shape starting at a code-unit position.
type Span struct{ Pos, Shape uint32 }

// Para encodes a paragraph at level: header, text (terminated by 13),
// char shapes, then the given control records (already at level+1).
func Para(level, paraShape, style int, text []uint16, spans []Span, ctrls ...[]byte) []byte {
	text = append(append([]uint16{}, text...), 13)
	hd := make([]byte, 22)
	binary.LittleEndian.PutUint32(hd, uint32(len(text)))
	binary.LittleEndian.PutUint16(hd[8:], uint16(paraShape))
	hd[10] = byte(style)
	out := Rec(tagParaHeader, level, hd)
	tb := make([]byte, 2*len(text))
	for i, c := range text {
		binary.LittleEndian.PutUint16(tb[2*i:], c)
	}
	out = append(out, Rec(tagParaText, level+1, tb)...)
	if len(spans) == 0 {
		spans = []Span{{0, 0}}
	}
	var cs []byte
	for _, s := range spans {
		cs = binary.LittleEndian.AppendUint32(cs, s.Pos)
		cs = binary.LittleEndian.AppendUint32(cs, s.Shape)
	}
	out = append(out, Rec(tagParaCharShape, level+1, cs)...)
	for _, c := range ctrls {
		out = append(out, c...)
	}
	return out
}

// ListHeader encodes a LIST_HEADER; cell gives (col,row,colSpan,rowSpan) for table cells.
func ListHeader(level, paras int, cell ...uint16) []byte {
	d := make([]byte, 8)
	binary.LittleEndian.PutUint16(d, uint16(paras))
	for _, v := range cell {
		d = binary.LittleEndian.AppendUint16(d, v)
	}
	if len(cell) > 0 {
		d = append(d, make([]byte, 18)...)
	}
	return Rec(tagListHeader, level, d)
}

// CharShape encodes a CHAR_SHAPE with the given property bits.
func CharShape(prop uint32) []byte {
	d := make([]byte, 72)
	binary.LittleEndian.PutUint32(d[46:], prop)
	return Rec(tagCharShape, 0, d)
}

// ParaShape encodes a PARA_SHAPE with head type (0 none,1 outline,2 number,3 bullet) and level.
func ParaShape(head, level uint32) []byte {
	d := make([]byte, 54)
	binary.LittleEndian.PutUint32(d, head<<23|level<<25)
	return Rec(tagParaShape, 0, d)
}

// Style encodes a STYLE record.
func Style(name, eng string) []byte {
	d := append(WStr(name), WStr(eng)...)
	return Rec(tagStyle, 0, append(d, make([]byte, 10)...))
}

// BinDataRec encodes an embedded BIN_DATA record.
func BinDataRec(id uint16, ext string) []byte {
	d := binary.LittleEndian.AppendUint16(nil, 1) // embedding, compression follows document
	d = binary.LittleEndian.AppendUint16(d, id)
	return Rec(tagBinData, 0, append(d, WStr(ext)...))
}

// Picture encodes a gso control whose shape component is a picture of binItem.
func Picture(level int, binItem uint16) []byte {
	sc := binary.LittleEndian.AppendUint32(nil, uint32('$')<<24|uint32('p')<<16|uint32('i')<<8|uint32('c'))
	pic := make([]byte, 80)
	binary.LittleEndian.PutUint16(pic[71:], binItem)
	out := CtrlHeader(level, "gso ", make([]byte, 40))
	out = append(out, Rec(tagShapeComponent, level+1, append(sc, make([]byte, 200)...))...)
	return append(out, Rec(tagPicture, level+2, pic)...)
}
