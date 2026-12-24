package hwpkit_test

// Regression tests for resource and injection issues found in review.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

// allocs returns the bytes allocated by fn.
func allocs(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

func hwpx(t testing.TB, section string, extra map[string][]byte) []byte {
	files := map[string][]byte{
		"mimetype":              []byte("application/hwp+zip"),
		"Contents/section0.xml": []byte(section),
	}
	for k, v := range extra {
		files[k] = v
	}
	return makeZip(t, files)
}

func TestManyTinyRunsLinear(t *testing.T) {
	const n = 80000
	sec := "<sec><p><run>" + strings.Repeat("<t>aaaaaaaaaa</t>", n) + "</run></p></sec>"
	hpf := "<package><metadata><title>" + strings.Repeat("a<!---->", n) + "</title></metadata></package>"
	data := hwpx(t, sec, map[string][]byte{"Contents/content.hpf": []byte(hpf)})
	start := time.Now()
	doc, err := open(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("%d runs took %v; merging must be linear", n, d)
	}
	if got := doc.Blocks()[0].(*hwpkit.Paragraph); len(got.Runs) != 1 || len(got.Runs[0].Text) != 10*n {
		t.Errorf("runs not merged: %d runs", len(got.Runs))
	}
	if len(doc.Meta.Title) != n {
		t.Errorf("title length %d", len(doc.Meta.Title))
	}
}

func TestCFBSelfLoopBounded(t *testing.T) {
	// 4096-byte sectors, 109 FAT sectors all being sector 0, whose entries
	// are all 0: every chain is a self-loop on sector 0.
	const ss = 4096
	b := make([]byte, ss*130) // large enough that 109 FAT sectors pass the size check
	copy(b, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	le := binary.LittleEndian
	le.PutUint16(b[0x1A:], 4)
	le.PutUint16(b[0x1C:], 0xFFFE)
	le.PutUint16(b[0x1E:], 12)
	le.PutUint16(b[0x20:], 6)
	le.PutUint32(b[0x2C:], 109)
	le.PutUint32(b[0x38:], 4096)
	le.PutUint32(b[0x44:], 0xFFFFFFFE)
	var err error
	used := allocs(func() { _, err = open(t, b) })
	if !errors.Is(err, hwpkit.ErrMalformed) {
		t.Errorf("err = %v", err)
	}
	if used > 64<<20 {
		t.Errorf("allocated %d MB for an %d-byte file", used>>20, len(b))
	}
}

func TestSparseTablesBounded(t *testing.T) {
	// 400 tables, each one cell far from the origin
	tbl := `<p><run><tbl><tr><tc><subList><p><run><t>x</t></run></p></subList><cellAddr colAddr="1023" rowAddr="1023"/><cellSpan colSpan="1" rowSpan="1"/></tc></tr></tbl></run></p>`
	data := hwpx(t, "<sec>"+strings.Repeat(tbl, 400)+"</sec>", nil)
	doc, err := open(t, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []md.TableMode{md.TablesAuto, md.TablesGFM} {
		var out bytes.Buffer
		used := allocs(func() {
			if err := md.Render(&out, doc, md.Options{Tables: mode}); err != nil {
				t.Fatal(err)
			}
		})
		if used > 256<<20 || out.Len() > 1<<20 {
			t.Errorf("mode %d: allocated %d MB, wrote %d bytes", mode, used>>20, out.Len())
		}
	}
}

func TestCarriageReturnCannotEscapeCodeSpan(t *testing.T) {
	sec := `<sec><p><run><equation><script>x&#13;&#13;&lt;div&gt;&lt;img src=x onerror=alert(1)&gt;&lt;/div&gt;</script></equation></run></p>` +
		`<p><run><t>a&#13;# heading&#13;- item</t></run></p></sec>`
	doc, err := open(t, hwpx(t, sec, nil))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	md.Render(&out, doc, md.Options{})
	s := out.String()
	if strings.Contains(s, "\r") || strings.Contains(s, "\n<div") || strings.Contains(s, "\n# ") || strings.Contains(s, "\n- ") {
		t.Errorf("line ending escaped its context:\n%q", s)
	}
}

func TestImageBudgetShared(t *testing.T) {
	// two entries with different names; each Open must draw on one shared allowance
	big := bytes.Repeat([]byte("A"), 6000)
	hpf := `<package><manifest><item id="a" href="BinData/a.png" media-type="image/png"/><item id="b" href="BinData/b.png" media-type="image/png"/></manifest></package>`
	sec := `<sec><p><run><pic><img binaryItemIDRef="a"/></pic><pic><img binaryItemIDRef="b"/></pic></run></p></sec>`
	data := hwpx(t, sec, map[string][]byte{"Contents/content.hpf": []byte(hpf), "BinData/a.png": big, "BinData/b.png": big})
	doc, err := open(t, data, hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 10000}))
	if err != nil {
		t.Fatal(err)
	}
	var errs []error
	for _, b := range doc.Blocks() {
		rc, err := b.(*hwpkit.Image).Open()
		if err == nil {
			_, err = io.Copy(io.Discard, rc)
			rc.Close()
		}
		errs = append(errs, err)
	}
	if errs[0] != nil || !errors.Is(errs[1], hwpkit.ErrLimit) {
		t.Errorf("image reads: %v", errs)
	}
}

func TestAssetsNeverOverwritten(t *testing.T) {
	doc, err := open(t, zipDir(t, "testdata/image"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keep := filepath.Join(dir, "image1.png")
	os.WriteFile(keep, []byte("mine"), 0o644)
	var out bytes.Buffer
	if err := md.Render(&out, doc, md.Options{AssetDir: dir, AssetPrefix: "img"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(keep); string(b) != "mine" {
		t.Errorf("existing file overwritten: %q", b)
	}
	if !strings.Contains(out.String(), "img/image1-2.png") {
		t.Errorf("image not saved under a new name:\n%s", out.String())
	}
}

func TestEmptyRecordsCharged(t *testing.T) {
	// 100000 empty records are 400 KB of stream but 4 MB of record headers in memory
	h5 := hwpkit.H5{Props: 1, Sections: [][]byte{make([]byte, 400000)}}
	if _, err := open(t, h5.Bytes(), hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 1 << 20})); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("err = %v, want ErrLimit", err)
	}
}

func TestHWP5ImageChargedOnce(t *testing.T) {
	img := bytes.Repeat([]byte("A"), 12000)
	sec := hwpkit.Para(0, 0, 0, hwpkit.Ctl(11, "gso "), nil, hwpkit.Picture(1, 1))
	h5 := hwpkit.H5{DocInfo: hwpkit.BinDataRec(1, "png"), Sections: [][]byte{sec}, Bins: map[string][]byte{"BIN0001.png": img}}
	doc, err := open(t, h5.Bytes(), hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 20000}))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := doc.Blocks()[0].(*hwpkit.Image).Open()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(rc); err != nil || len(got) != len(img) {
		t.Errorf("read %d bytes, %v; stored and delivered bytes must not both be charged", len(got), err)
	}
}

func TestPreviewLimits(t *testing.T) {
	prv := hwpkit.BuildCFB(map[string][]byte{"PrvText": make([]byte, 100)})
	if _, err := hwpkit.Preview(bytes.NewReader(prv), int64(len(prv)), hwpkit.WithLimits(hwpkit.Limits{MaxFileSize: 10})); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("err = %v, want ErrLimit", err)
	}
}
