package hwpkit_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

// HWP 5.0 record tags used by the fixtures below.
const (
	tagTable          = 77
	tagShapeComponent = 76
	tagEqEdit         = 88
)

// docInfo mirrors testdata/header.xml: the same char shapes, paragraph
// shapes and styles under the same ids.
func docInfo(bins ...[]byte) []byte {
	var d []byte
	for _, prop := range []uint32{
		0,         // plain
		2,         // bold
		1 | 1<<2,  // italic, underline below
		1 << 18,   // strikeout
		1 << 15,   // superscript
		2 | 3<<26, // bold; strikeout shape bits set but strikeout off
	} {
		d = append(d, hwpkit.CharShape(prop)...)
	}
	for _, ps := range [][2]uint32{{0, 0}, {1, 0}, {1, 1}, {3, 0}, {2, 1}, {1, 6}} {
		d = append(d, hwpkit.ParaShape(ps[0], ps[1])...)
	}
	d = append(d, hwpkit.Style("바탕글", "Normal")...)
	d = append(d, hwpkit.Style("개요 3", "Outline 3")...)
	d = append(d, hwpkit.Style("내 제목", "Heading 2")...)
	for _, b := range bins {
		d = append(d, b...)
	}
	return d
}

type seg struct {
	text  string
	shape uint32
}

func runs(segs ...seg) ([]uint16, []hwpkit.Span) {
	var u []uint16
	var spans []hwpkit.Span
	for _, s := range segs {
		spans = append(spans, hwpkit.Span{Pos: uint32(len(u)), Shape: s.shape})
		u = append(u, hwpkit.T(s.text)...)
	}
	return u, spans
}

func cat(parts ...[]uint16) []uint16 {
	var out []uint16
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func plain(level int, s string) []byte { return hwpkit.Para(level, 0, 0, hwpkit.T(s), nil) }

// basicHWP5 is testdata/basic written as HWP 5.0.
func basicHWP5() hwpkit.H5 {
	T, C := hwpkit.T, hwpkit.Ctl
	fmtText, fmtSpans := runs(seg{"보통 ", 0}, seg{"굵게 ", 1}, seg{"이어서", 1}, seg{", ", 0}, seg{"기울임 밑줄", 2},
		seg{", ", 0}, seg{"취소선", 3}, seg{", x", 0}, seg{"2", 4}, seg{" 3D는 취소선 아님", 5})
	link := binary.LittleEndian.AppendUint32(nil, 0)
	link = append(link, 0)
	link = append(link, hwpkit.WStr(`https\://example.com/a b;1;0;0;`)...)
	link = binary.LittleEndian.AppendUint32(link, 1)
	sec0 := join(
		hwpkit.Para(0, 1, 0, cat(C(2, "secd"), C(2, "cold"), T("  개요 수준 1")), nil,
			hwpkit.CtrlHeader(1, "secd", nil), hwpkit.CtrlHeader(1, "cold", nil)),
		hwpkit.Para(0, 2, 0, T("개요 수준 2"), nil),
		hwpkit.Para(0, 0, 1, T("스타일 이름으로 수준 3"), nil),
		hwpkit.Para(0, 0, 2, T("영문 스타일 이름으로 수준 2"), nil),
		hwpkit.Para(0, 5, 0, T("개요 수준 7"), nil),
		hwpkit.Para(0, 0, 0, fmtText, fmtSpans),
		hwpkit.Para(0, 0, 0, cat(T("첫 줄"), []uint16{10}, T("둘째 줄"), C(9, ""), T("탭"), []uint16{30}, T("묶음"), []uint16{31}, T("고정")), nil),
		plain(0, "      # 2026. 8. 이스케이프 * _ [x] <b> | ~"),
		plain(0, "1. 번호처럼 보이는 본문"),
		hwpkit.Para(0, 3, 0, T("글머리표"), nil),
		hwpkit.Para(0, 4, 0, T("번호 깊이 1"), nil),
		hwpkit.Para(0, 0, 0, cat(T("각주가 달린 문장"), C(17, "fn  "), T("과 미주"), C(17, "en  "), T(".")), nil,
			hwpkit.CtrlHeader(1, "fn  ", nil), hwpkit.ListHeader(2, 1),
			hwpkit.Para(2, 0, 0, cat(C(18, "atno"), T(" 각주 내용")), nil, hwpkit.CtrlHeader(3, "atno", nil)),
			hwpkit.CtrlHeader(1, "en  ", nil), hwpkit.ListHeader(2, 2), plain(2, "미주 첫 문단"), plain(2, "미주 둘째 문단")),
		hwpkit.Para(0, 0, 0, cat(T("링크: "), C(3, "%hlk"), T("예시"), C(4, ""), T(" 끝")), nil,
			hwpkit.CtrlHeader(1, "%hlk", link)),
		hwpkit.Para(0, 0, 0, cat(T("수식 앞"), C(11, "eqed")), nil,
			hwpkit.CtrlHeader(1, "eqed", make([]byte, 40)),
			hwpkit.Rec(tagEqEdit, 2, append(make([]byte, 4), hwpkit.WStr("a` over `b")...))),
		hwpkit.Para(0, 0, 0, cat(C(11, "gso "), C(11, "gso ")), nil,
			hwpkit.CtrlHeader(1, "gso ", make([]byte, 40)),
			hwpkit.Rec(tagShapeComponent, 2, []byte{'c', 'e', 'r', '$'}), hwpkit.ListHeader(3, 1), plain(3, "글상자"),
			hwpkit.CtrlHeader(1, "gso ", make([]byte, 40)),
			hwpkit.Rec(tagShapeComponent, 2, []byte{'n', 'i', 'l', '$'})),
		hwpkit.Para(0, 0, 0, nil, nil),
	)
	return hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{sec0, plain(0, "둘째 구역")}}
}

func cell(level int, col, row, colSpan, rowSpan uint16, paras ...[]byte) []byte {
	return join(append([][]byte{hwpkit.ListHeader(level, len(paras), col, row, colSpan, rowSpan)}, paras...)...)
}

func table(level int, caption []byte, cells ...[]byte) []byte {
	out := hwpkit.CtrlHeader(level, "tbl ", make([]byte, 40))
	if caption != nil {
		out = join(out, hwpkit.ListHeader(level+1, 1), caption)
	}
	out = join(out, hwpkit.Rec(tagTable, level+1, make([]byte, 20)))
	return join(append([][]byte{out}, cells...)...)
}

// tablesHWP5 is testdata/tables written as HWP 5.0.
func tablesHWP5() hwpkit.H5 {
	T, C := hwpkit.T, hwpkit.Ctl
	bold := func(level int, s string) []byte {
		return hwpkit.Para(level, 0, 0, T(s), []hwpkit.Span{{Pos: 0, Shape: 1}})
	}
	nested := hwpkit.Para(2, 0, 0, C(11, "tbl "), nil,
		table(3, nil, cell(4, 0, 0, 1, 1, plain(4, "안1")), cell(4, 1, 0, 1, 1, plain(4, "안2"))))
	sec := join(
		plain(0, "병합 없는 표"),
		hwpkit.Para(0, 0, 0, C(11, "tbl "), nil, table(1, plain(2, "표 1. 캡션"),
			cell(2, 0, 0, 1, 1, bold(2, "항목")), cell(2, 1, 0, 1, 1, bold(2, "값")),
			cell(2, 0, 1, 1, 1, plain(2, "a|b")), cell(2, 1, 1, 1, 1, plain(2, "첫째"), plain(2, "둘째")))),
		hwpkit.Para(0, 0, 0, cat(T("병합과 중첩이 있는 표"), C(11, "tbl ")), nil, table(1, nil,
			cell(2, 0, 0, 1, 2, plain(2, "세로 병합")), cell(2, 1, 0, 2, 1, bold(2, "가로 병합 & 굵게")),
			cell(2, 1, 1, 1, 1, plain(2, "B")), cell(2, 2, 1, 1, 1, nested))),
	)
	return hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{sec}}
}

// imageHWP5 is testdata/image written as HWP 5.0.
func imageHWP5(t testing.TB) hwpkit.H5 {
	T, C := hwpkit.T, hwpkit.Ctl
	png, err := os.ReadFile("testdata/image/BinData/image1.png")
	if err != nil {
		t.Fatal(err)
	}
	sec := join(
		hwpkit.Para(0, 0, 0, cat(C(16, "head"), C(16, "foot"), T("본문 첫 문단")), nil,
			hwpkit.CtrlHeader(1, "head", nil), hwpkit.ListHeader(2, 1), plain(2, "머리말"),
			hwpkit.CtrlHeader(1, "foot", nil), hwpkit.ListHeader(2, 1), plain(2, "꼬리말")),
		hwpkit.Para(0, 0, 0, C(11, "gso "), nil, hwpkit.Picture(1, 1)),
		hwpkit.Para(0, 0, 0, C(11, "tbl "), nil, table(1, nil,
			cell(2, 0, 0, 1, 1, hwpkit.Para(2, 0, 0, cat(T("셀 안 그림"), C(11, "gso ")), nil, hwpkit.Picture(3, 1))))),
		hwpkit.Para(0, 0, 0, C(11, "gso "), nil, hwpkit.Picture(1, 9)),
	)
	return hwpkit.H5{DocInfo: docInfo(hwpkit.BinDataRec(1, "png")), Sections: [][]byte{sec},
		Bins: map[string][]byte{"BIN0001.png": png}}
}

// sectionsJSON is the model without metadata and image names, which
// legitimately differ between the two formats.
func sectionsJSON(t *testing.T, doc *hwpkit.Document) string {
	t.Helper()
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	json.Unmarshal(js, &v)
	var strip func(any)
	strip = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			if x["type"] == "image" {
				delete(x, "name")
			}
			for _, c := range x {
				strip(c)
			}
		case []any:
			for _, c := range x {
				strip(c)
			}
		}
	}
	strip(v["sections"])
	out, _ := json.MarshalIndent(v["sections"], "", " ")
	return string(out)
}

// TestHWP5MatchesHWPX is the v0.2 completion check: the same document in
// both formats yields the same model.
func TestHWP5MatchesHWPX(t *testing.T) {
	for _, tc := range []struct {
		name string
		h5   hwpkit.H5
	}{{"basic", basicHWP5()}, {"tables", tablesHWP5()}, {"image", imageHWP5(t)}} {
		for _, props := range []uint32{0, 1} {
			tc.h5.Props = props
			hx, err := open(t, zipDir(t, filepath.Join("testdata", tc.name)))
			if err != nil {
				t.Fatal(err)
			}
			h5, err := open(t, tc.h5.Bytes())
			if err != nil {
				t.Fatalf("%s (props %d): %v", tc.name, props, err)
			}
			if h5.Meta.Format != "HWP" || h5.Meta.Version != "5.1.0.1" {
				t.Errorf("%s: meta %+v", tc.name, h5.Meta)
			}
			if got, want := sectionsJSON(t, h5), sectionsJSON(t, hx); got != want {
				t.Errorf("%s (props %d): HWP5 model differs from HWPX\n--- hwp5 ---\n%s\n--- hwpx ---\n%s", tc.name, props, got, want)
			}
			if tc.name == "basic" {
				want, _ := os.ReadFile("testdata/basic/want.gfm.md")
				if got := render(t, h5, md.Options{Tables: md.TablesGFM}); !bytes.Equal(got, want) {
					t.Errorf("basic markdown differs:\n%s", got)
				}
			}
			if tc.name == "image" {
				img := h5.Blocks()[1].(*hwpkit.Image)
				rc, err := img.Open()
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(rc)
				if !bytes.Equal(got, tc.h5.Bins["BIN0001.png"]) {
					t.Errorf("image bytes (props %d) = %q", props, got)
				}
			}
		}
	}
}

func TestHWP5Errors(t *testing.T) {
	h := basicHWP5()
	h.Props = 1 << 1
	if _, err := open(t, h.Bytes()); !errors.Is(err, hwpkit.ErrEncrypted) {
		t.Errorf("password: err = %v", err)
	}
	h.Props = 1 << 2
	if _, err := open(t, h.Bytes()); !errors.Is(err, hwpkit.ErrEncrypted) {
		t.Errorf("distribution: err = %v", err)
	}
	// a compound file that is not an HWP document
	if _, err := open(t, hwpkit.BuildCFB(map[string][]byte{"WordDocument": []byte("x")})); !errors.Is(err, hwpkit.ErrNotHWP) {
		t.Errorf("other CFB: err = %v", err)
	}
	// record claiming more bytes than the stream holds
	h = hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{{0x42, 0x00, 0xF0, 0x7F}}}
	if _, err := open(t, h.Bytes()); !errors.Is(err, hwpkit.ErrMalformed) {
		t.Errorf("oversized record: err = %v", err)
	}
	// tables nested past the depth limit
	inner := plain(0, "bottom")
	for i := 0; i < 40; i++ {
		inner = shift(inner, 2)
		inner = hwpkit.Para(0, 0, 0, hwpkit.Ctl(11, "tbl "), nil, table(1, nil, join(hwpkit.ListHeader(2, 1, 0, 0, 1, 1), inner)))
	}
	h = hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{inner}}
	if _, err := open(t, h.Bytes()); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("depth: err = %v", err)
	}
	h.Props = 1
	if _, err := open(t, h.Bytes(), hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 2000})); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("decompression budget: err = %v", err)
	}
}

// shift raises the level of every record in b by n.
func shift(b []byte, n int) []byte {
	out := append([]byte{}, b...)
	for i := 0; i+4 <= len(out); {
		h := binary.LittleEndian.Uint32(out[i:])
		size := int(h >> 20)
		hl := 4
		if size == 0xFFF {
			size, hl = int(binary.LittleEndian.Uint32(out[i+4:])), 8
		}
		level := (h>>10&0x3FF + uint32(n)) & 0x3FF
		binary.LittleEndian.PutUint32(out[i:], h&^(0x3FF<<10)|level<<10)
		i += hl + size
	}
	return out
}

func TestCFBCorruption(t *testing.T) {
	good := basicHWP5().Bytes()
	dirStart := binary.LittleEndian.Uint32(good[0x30:])
	for name, patch := range map[string]func([]byte){
		"directory chain loops": func(b []byte) { binary.LittleEndian.PutUint32(b[512+4*dirStart:], dirStart) },
		"FAT sector count huge": func(b []byte) { binary.LittleEndian.PutUint32(b[0x2C:], 0xFFFFFF) },
		"sector out of file":    func(b []byte) { binary.LittleEndian.PutUint32(b[0x30:], 0xFFFFF) },
		"bad sector shift":      func(b []byte) { binary.LittleEndian.PutUint16(b[0x1E:], 30) },
		"truncated":             nil,
	} {
		b := append([]byte{}, good...)
		if patch != nil {
			patch(b)
		} else {
			b = b[:len(b)/2]
		}
		if _, err := open(t, b); !errors.Is(err, hwpkit.ErrMalformed) && !errors.Is(err, hwpkit.ErrLimit) && !errors.Is(err, hwpkit.ErrNotHWP) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestPreview(t *testing.T) {
	prv := hwpkit.BuildCFB(map[string][]byte{"PrvText": {'a', 0, '\r', 0, '\n', 0, 0x00, 0xAC}})
	got, err := hwpkit.Preview(bytes.NewReader(prv), int64(len(prv)))
	if err != nil || got != "a\n가" {
		t.Errorf("Preview = %q, %v", got, err)
	}
	z := makeZip(t, map[string][]byte{"mimetype": []byte("application/hwp+zip"), "Preview/PrvText.txt": []byte("미리\r\n보기")})
	if got, err := hwpkit.Preview(bytes.NewReader(z), int64(len(z))); err != nil || got != "미리\n보기" {
		t.Errorf("Preview(hwpx) = %q, %v", got, err)
	}
}

// TestRowCoveredBySpans: row 1 has no cells of its own (both cells of row 0
// span two rows). Both formats must keep it as an empty row, or the HTML
// table would shift row 2 up.
func TestRowCoveredBySpans(t *testing.T) {
	tc := func(col, row, rs int, text string) string {
		return `<tc><subList><p><run><t>` + text + `</t></run></p></subList><cellAddr colAddr="` + itoa(col) + `" rowAddr="` + itoa(row) + `"/><cellSpan colSpan="1" rowSpan="` + itoa(rs) + `"/></tc>`
	}
	sec := `<sec><p><run><tbl><tr>` + tc(0, 0, 2, "a") + tc(1, 0, 2, "b") + `</tr><tr>` + tc(0, 2, 1, "c") + tc(1, 2, 1, "d") + `</tr></tbl></run></p></sec>`
	hx, err := open(t, hwpx(t, sec, nil))
	if err != nil {
		t.Fatal(err)
	}
	h5 := hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{hwpkit.Para(0, 0, 0, hwpkit.Ctl(11, "tbl "), nil, table(1, nil,
		cell(2, 0, 0, 1, 2, plain(2, "a")), cell(2, 1, 0, 1, 2, plain(2, "b")),
		cell(2, 0, 2, 1, 1, plain(2, "c")), cell(2, 1, 2, 1, 1, plain(2, "d"))))}}
	hw, err := open(t, h5.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]*hwpkit.Document{"hwpx": hx, "hwp5": hw} {
		rows := doc.Blocks()[0].(*hwpkit.Table).Rows
		if len(rows) != 3 || len(rows[1]) != 0 || len(rows[2]) != 2 {
			t.Errorf("%s: rows = %d, want 3 with an empty middle row", name, len(rows))
		}
		got := render(t, doc, md.Options{})
		if strings.Count(string(got), "<tr>") != 3 {
			t.Errorf("%s: html rows:\n%s", name, got)
		}
	}
}

// TestFieldInsideLink: a click-here field nested in a hyperlink must not end the link.
func TestFieldInsideLink(t *testing.T) {
	sec := `<sec><p><run><ctrl><fieldBegin type="HYPERLINK" id="1"><parameters><stringParam name="Command">https\://x.kr;1;0;0;</stringParam></parameters></fieldBegin></ctrl>` +
		`<t>a</t><ctrl><fieldBegin type="CLICK_HERE" id="2"/></ctrl><t>b</t><ctrl><fieldEnd beginIDRef="2"/></ctrl><t>c</t>` +
		`<ctrl><fieldEnd beginIDRef="1"/></ctrl><t> d</t></run></p></sec>`
	hx, err := open(t, hwpx(t, sec, nil))
	if err != nil {
		t.Fatal(err)
	}
	link := append(binary.LittleEndian.AppendUint32(nil, 0), 0)
	link = append(link, hwpkit.WStr(`https\://x.kr;1;0;0;`)...)
	T, C := hwpkit.T, hwpkit.Ctl
	h5 := hwpkit.H5{DocInfo: docInfo(), Sections: [][]byte{hwpkit.Para(0, 0, 0,
		cat(C(3, "%hlk"), T("a"), C(3, "%clk"), T("b"), C(4, ""), T("c"), C(4, ""), T(" d")), nil,
		hwpkit.CtrlHeader(1, "%hlk", link), hwpkit.CtrlHeader(1, "%clk", make([]byte, 8)))}}
	hw, err := open(t, h5.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]*hwpkit.Document{"hwpx": hx, "hwp5": hw} {
		runs := doc.Blocks()[0].(*hwpkit.Paragraph).Runs
		if len(runs) != 2 || runs[0].Text != "abc" || runs[0].Link != "https://x.kr" || runs[1].Link != "" {
			t.Errorf("%s: runs = %+v", name, runs)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
