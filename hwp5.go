package hwpkit

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// HWP 5.0 record tags (HWPTAG_BEGIN = 16).
const (
	tagBinData        = 18
	tagCharShape      = 21
	tagParaShape      = 25
	tagStyle          = 26
	tagParaHeader     = 66
	tagParaText       = 67
	tagParaCharShape  = 68
	tagCtrlHeader     = 71
	tagListHeader     = 72
	tagShapeComponent = 76
	tagTable          = 77
	tagPicture        = 85
	tagEqEdit         = 88
)

// FileHeader property bits.
const (
	hwpCompressed   = 1 << 0
	hwpPassword     = 1 << 1
	hwpDistribution = 1 << 2
)

var le = binary.LittleEndian

type record struct {
	tag, level int
	data       []byte
}

type hwp5 struct {
	c          *cfb
	compressed bool
	budget     *budget // parsing
	images     *budget // all Image.Open calls of this document together
	lim        Limits
	h          *header
	bins       []hwp5Bin // BIN_DATA records; pictures refer to them 1-based
}

type hwp5Bin struct {
	stream, ext string
	compress    int // 0 follow the document, 1 deflated, 2 stored
}

func openHWP5(r io.ReaderAt, size int64, lim Limits) (*Document, error) {
	parse := newBudget(lim.MaxDecompressed)
	c, err := openCFB(r, size, parse)
	if err != nil {
		return nil, err
	}
	if _, ok := c.entries["FileHeader"]; !ok {
		return nil, ErrNotHWP // some other compound file (Word, Excel …)
	}
	fh, err := c.stream("FileHeader")
	if err != nil {
		return nil, err
	}
	if len(fh) < 40 || !bytes.HasPrefix(fh, []byte("HWP Document File")) {
		return nil, ErrNotHWP
	}
	ver := le.Uint32(fh[32:])
	props := le.Uint32(fh[36:])
	if ver>>24 != 5 {
		return nil, fmt.Errorf("%w: HWP %d.x", ErrUnsupportedVersion, ver>>24)
	}
	if props&hwpPassword != 0 {
		return nil, ErrEncrypted
	}
	if props&hwpDistribution != 0 {
		return nil, fmt.Errorf("%w: distribution document (supported from v0.3)", ErrEncrypted)
	}

	p := &hwp5{c: c, compressed: props&hwpCompressed != 0, budget: parse, images: newBudget(lim.MaxDecompressed), lim: lim, h: newHeader()}
	doc := &Document{Meta: Meta{Format: "HWP", Version: fmt.Sprintf("%d.%d.%d.%d", ver>>24, ver>>16&0xFF, ver>>8&0xFF, ver&0xFF)}}

	di, err := p.records("DocInfo")
	if err != nil {
		return nil, err
	}
	p.docInfo(di)
	p.summary(&doc.Meta)

	for _, name := range p.sectionStreams() {
		recs, err := p.records(name)
		if err != nil {
			return nil, err
		}
		sp := &h5Section{p: p, recs: recs}
		if err := sp.parse(); err != nil {
			return nil, err
		}
		doc.Sections = append(doc.Sections, &sp.sec)
	}
	return doc, nil
}

func (p *hwp5) sectionStreams() []string {
	var names []string
	for name := range p.c.entries {
		if n, ok := strings.CutPrefix(name, "BodyText/Section"); ok {
			if _, err := strconv.Atoi(n); err == nil {
				names = append(names, name)
			}
		}
	}
	num := func(s string) int { n, _ := strconv.Atoi(strings.TrimPrefix(s, "BodyText/Section")); return n }
	sort.Slice(names, func(i, j int) bool { return num(names[i]) < num(names[j]) })
	return names
}

// data returns a stream, inflated when the document is compressed.
func (p *hwp5) data(name string, compressed bool) ([]byte, error) {
	raw, err := p.c.stream(name) // charged to the budget while read
	if err != nil {
		return nil, err
	}
	if !compressed {
		return raw, nil
	}
	out, err := io.ReadAll(p.budget.reader(flate.NewReader(bytes.NewReader(raw))))
	if err != nil {
		if err == ErrLimit {
			return nil, err
		}
		return nil, fmt.Errorf("%w: inflate %s: %v", ErrMalformed, name, err)
	}
	return out, nil
}

func (p *hwp5) records(name string) ([]record, error) {
	b, err := p.data(name, p.compressed)
	if err != nil {
		return nil, err
	}
	return parseRecords(b, p.budget)
}

// parseRecords splits a stream into records: a 32-bit header of tag (10
// bits), level (10 bits) and size (12 bits; 0xFFF means a 32-bit size follows).
// Each record is charged to bud: an empty record is 4 bytes in the stream
// but 40 here, so a stream of them would otherwise cost ten times its
// inflated size.
func parseRecords(b []byte, bud *budget) ([]record, error) {
	// A guess at the count from typical record sizes; no more than the bytes already charged for b.
	out := make([]record, 0, len(b)/48)
	for len(b) > 0 {
		if err := bud.take(int64(unsafe.Sizeof(record{}))); err != nil {
			return nil, fmt.Errorf("%w: too many records", err)
		}
		if len(b) < 4 {
			return nil, fmt.Errorf("%w: truncated record header", ErrMalformed)
		}
		h := le.Uint32(b)
		b = b[4:]
		size := int64(h >> 20)
		if size == 0xFFF {
			if len(b) < 4 {
				return nil, fmt.Errorf("%w: truncated record size", ErrMalformed)
			}
			size = int64(le.Uint32(b))
			b = b[4:]
		}
		if size > int64(len(b)) {
			return nil, fmt.Errorf("%w: record of %d bytes with %d left", ErrMalformed, size, len(b))
		}
		out = append(out, record{tag: int(h & 0x3FF), level: int(h >> 10 & 0x3FF), data: b[:size]})
		b = b[size:]
	}
	return out, nil
}

// docInfo fills the shared header model (the same one HWPX uses) from
// CHAR_SHAPE, PARA_SHAPE and STYLE records, whose ids are their order.
func (p *hwp5) docInfo(recs []record) {
	var nChar, nPara, nStyle int
	for _, r := range recs {
		d := r.data
		switch r.tag {
		case tagCharShape:
			cf := &charFmt{}
			if len(d) >= 50 {
				a := le.Uint32(d[46:])
				cf.italic = a&1 != 0
				cf.bold = a&2 != 0
				cf.underline = a>>2&3 != 0
				cf.sup = a&(1<<15) != 0
				cf.sub = a&(1<<16) != 0
				cf.strike = a>>18&7 != 0
			}
			p.h.chars[strconv.Itoa(nChar)] = cf
			nChar++
		case tagParaShape:
			pf := &paraFmt{headType: "NONE"}
			if len(d) >= 4 {
				a := le.Uint32(d)
				pf.headType = [...]string{"NONE", "OUTLINE", "NUMBER", "BULLET"}[a>>23&3]
				pf.level = int(a >> 25 & 7)
			}
			p.h.paras[strconv.Itoa(nPara)] = pf
			nPara++
		case tagStyle:
			name, rest := wstr(d)
			eng, _ := wstr(rest)
			lv := styleLevel(name)
			if lv == 0 {
				lv = styleLevel(eng)
			}
			p.h.styles[strconv.Itoa(nStyle)] = lv
			nStyle++
		case tagBinData:
			p.bins = append(p.bins, binData(d))
		}
	}
}

// binData decodes a BIN_DATA record into the name of its BinData stream.
func binData(d []byte) hwp5Bin {
	if len(d) < 2 {
		return hwp5Bin{}
	}
	prop := le.Uint16(d)
	typ, comp := prop&0xF, int(prop>>4&3)
	d = d[2:]
	if typ == 0 || len(d) < 2 { // link to an external file: no data inside
		return hwp5Bin{}
	}
	id := le.Uint16(d)
	ext, _ := wstr(d[2:])
	ext = strings.ToLower(ext)
	return hwp5Bin{stream: fmt.Sprintf("BinData/BIN%04X.%s", id, ext), ext: ext, compress: comp}
}

// wstr reads a WORD length followed by that many UTF-16 code units.
func wstr(d []byte) (string, []byte) {
	if len(d) < 2 {
		return "", nil
	}
	n := int(le.Uint16(d))
	d = d[2:]
	if 2*n > len(d) {
		n = len(d) / 2
	}
	return u16(d[:2*n]), d[2*n:]
}

func u16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

var mediaTypes = map[string]string{
	"png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif",
	"bmp": "image/bmp", "tif": "image/tiff", "tiff": "image/tiff", "wmf": "image/x-wmf", "emf": "image/x-emf",
}

// image builds an Image for a 1-based BinItem id.
func (p *hwp5) image(id int) *Image {
	if id < 1 || id > len(p.bins) || p.bins[id-1].stream == "" {
		return &Image{Name: fmt.Sprintf("bin%d", id)}
	}
	b := p.bins[id-1]
	img := &Image{Name: b.stream[len("BinData/"):], MediaType: mediaTypes[b.ext]}
	if _, ok := p.c.entries[b.stream]; ok {
		img.open = func() (io.ReadCloser, error) {
			// The stored bytes are bounded by the file size; only what the caller
			// reads is charged to the shared image allowance, as in HWPX.
			raw, err := p.c.read(b.stream, newBudget(p.lim.MaxDecompressed))
			if err != nil {
				return nil, err
			}
			var r io.Reader = bytes.NewReader(raw)
			if b.compress == 1 || b.compress == 0 && p.compressed {
				r = flate.NewReader(r)
			}
			return io.NopCloser(p.images.reader(r)), nil
		}
	}
	return img
}
