package hwpkit_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

var update = flag.Bool("update", false, "rewrite golden files")

// zipDir packs a fixture tree into an HWPX archive in memory. Files named
// want.* are goldens, not package content. testdata/header.xml is used
// when the fixture has none.
func zipDir(t testing.TB, dir string) []byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), "want.") {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["Contents/header.xml"]; !ok {
		h, err := os.ReadFile("testdata/header.xml")
		if err != nil {
			t.Fatal(err)
		}
		files["Contents/header.xml"] = h
	}
	return makeZip(t, files)
}

func makeZip(t testing.TB, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string) {
		w, err := zw.Create(name)
		if err == nil {
			_, err = w.Write(files[name])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := files["mimetype"]; ok {
		write("mimetype")
	}
	for name := range files {
		if name != "mimetype" {
			write(name)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func open(t testing.TB, data []byte, opts ...hwpkit.Option) (*hwpkit.Document, error) {
	return hwpkit.Open(bytes.NewReader(data), int64(len(data)), opts...)
}

func golden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func render(t *testing.T, doc *hwpkit.Document, o md.Options) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := md.Render(&b, doc, o); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestGolden(t *testing.T) {
	for _, name := range []string{"basic", "tables", "image"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			doc, err := open(t, zipDir(t, dir))
			if err != nil {
				t.Fatal(err)
			}
			assets := t.TempDir()
			golden(t, filepath.Join(dir, "want.md"), render(t, doc, md.Options{AssetDir: assets, AssetPrefix: "img", HeaderFooter: true}))
			golden(t, filepath.Join(dir, "want.gfm.md"), render(t, doc, md.Options{Tables: md.TablesGFM}))

			js, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			golden(t, filepath.Join(dir, "want.json"), append(js, '\n'))

			var txt bytes.Buffer
			if err := doc.WriteText(&txt); err != nil {
				t.Fatal(err)
			}
			golden(t, filepath.Join(dir, "want.txt"), txt.Bytes())

			if name == "image" {
				got, err := os.ReadFile(filepath.Join(assets, "image1.png"))
				want, _ := os.ReadFile(filepath.Join(dir, "BinData", "image1.png"))
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("saved image = %q, %v; want %q", got, err, want)
				}
			}
		})
	}
}

func TestDetect(t *testing.T) {
	cfb := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 504)...)
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, hwpkit.ErrNotHWP},
		{"text", []byte("hello world"), hwpkit.ErrNotHWP},
		{"hwp3", []byte("HWP Document File V3.00 \x1a\x01\x02\x03\x04\x05"), hwpkit.ErrUnsupportedVersion},
		{"cfb all zero", cfb, hwpkit.ErrMalformed},
		{"plain zip", makeZip(t, map[string][]byte{"a.txt": []byte("x")}), hwpkit.ErrNotHWP},
		{"broken zip", []byte("PK\x03\x04garbage"), hwpkit.ErrMalformed},
		{"encrypted", makeZip(t, map[string][]byte{
			"mimetype":              []byte("application/hwp+zip"),
			"META-INF/manifest.xml": []byte(`<odf:manifest xmlns:odf="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"><odf:file-entry><odf:encryption-data/></odf:file-entry></odf:manifest>`),
		}), hwpkit.ErrEncrypted},
		{"bad xml", makeZip(t, map[string][]byte{
			"mimetype":              []byte("application/hwp+zip"),
			"Contents/section0.xml": []byte(`<sec><p><run><t>unclosed`),
		}), hwpkit.ErrMalformed},
	} {
		if _, err := open(t, tc.data); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestLimits(t *testing.T) {
	data := zipDir(t, "testdata/basic")
	if _, err := open(t, data, hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 1000})); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("decompression budget: err = %v", err)
	}
	if _, err := open(t, data, hwpkit.WithLimits(hwpkit.Limits{MaxFileSize: 10})); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("file size: err = %v", err)
	}

	// 40 tables nested in each other's cells
	inner := `<p><run><t>bottom</t></run></p>`
	for i := 0; i < 40; i++ {
		inner = `<p><run><tbl><tr><tc><subList>` + inner + `</subList></tc></tr></tbl></run></p>`
	}
	deep := makeZip(t, map[string][]byte{
		"mimetype":              []byte("application/hwp+zip"),
		"Contents/section0.xml": []byte(`<sec>` + inner + `</sec>`),
	})
	if _, err := open(t, deep); !errors.Is(err, hwpkit.ErrLimit) {
		t.Errorf("depth: err = %v", err)
	}
	if _, err := open(t, deep, hwpkit.WithLimits(hwpkit.Limits{MaxDepth: 200})); err != nil {
		t.Errorf("depth within raised limit: err = %v", err)
	}
}

func TestAssetNameCannotEscape(t *testing.T) {
	data := makeZip(t, map[string][]byte{
		"mimetype":                 []byte("application/hwp+zip"),
		`BinData/..\..\evil.png`:   []byte("x"),
		"Contents/content.hpf":     []byte(`<package><manifest><item id="i" href="BinData/..\..\evil.png" media-type="image/png"/></manifest></package>`),
		"Contents/section0.xml":    []byte(`<sec><p><run><pic><img binaryItemIDRef="i"/></pic></run></p></sec>`),
		"Contents/../../evil2.png": []byte("x"),
	})
	doc, err := open(t, data)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	assets := filepath.Join(root, "a", "b")
	render(t, doc, md.Options{AssetDir: assets})
	var found []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			found = append(found, p)
		}
		return nil
	})
	if len(found) != 1 || filepath.Dir(found[0]) != assets {
		t.Errorf("files written: %v, want one file inside %s", found, assets)
	}
}

// TestReal smoke-tests documents saved by Hangul: testdata/real/*.hwpx
// (not committed) plus any glob in $HWPKIT_REAL.
func TestReal(t *testing.T) {
	paths, _ := filepath.Glob("testdata/real/*.hwp*")
	if g := os.Getenv("HWPKIT_REAL"); g != "" {
		more, _ := filepath.Glob(g)
		paths = append(paths, more...)
	}
	if len(paths) == 0 {
		t.Skip("no real documents")
	}
	for _, p := range paths {
		doc, err := hwpkit.OpenFile(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if len(doc.Blocks()) == 0 {
			t.Errorf("%s: no blocks", p)
		}
		render(t, doc, md.Options{AssetDir: t.TempDir()})
		js, err := json.Marshal(doc)
		if err != nil {
			t.Errorf("%s: json: %v", p, err)
		}
		// Hangul's own preview text must reappear in what we extracted.
		data, _ := os.ReadFile(p)
		prv, err := hwpkit.Preview(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Errorf("%s: preview: %v", p, err)
			continue
		}
		var words, found int
		var missing []string
		for _, w := range strings.Fields(strings.NewReplacer("<", " ", ">", " ").Replace(prv)) {
			if w, _ := json.Marshal(w); len(w) > 2 {
				words++
				if bytes.Contains(js, w[1:len(w)-1]) {
					found++
				} else if len(missing) < 10 {
					missing = append(missing, string(w))
				}
			}
		}
		if words > 0 && float64(found)/float64(words) < 0.95 {
			t.Errorf("%s: only %d of %d preview words found in the model; missing %v", filepath.Base(p), found, words, missing)
		}
		t.Logf("%s: %d/%d preview words, missing %v", filepath.Base(p), found, words, missing)
	}
}

func FuzzOpen(f *testing.F) {
	hwpkit.SetRecoverPanics(false)
	for _, name := range []string{"basic", "tables", "image"} {
		f.Add(zipDir(f, filepath.Join("testdata", name)))
	}
	for i, h := range []hwpkit.H5{basicHWP5(), tablesHWP5(), imageHWP5(f)} {
		h.Props = uint32(i % 2) // compressed and not
		f.Add(h.Bytes())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		hwpkit.Preview(bytes.NewReader(data), int64(len(data)))
		doc, err := open(t, data, hwpkit.WithLimits(hwpkit.Limits{MaxDecompressed: 8 << 20}))
		if err != nil {
			return
		}
		for _, b := range doc.Blocks() {
			if img, ok := b.(*hwpkit.Image); ok && img.HasData() {
				if rc, err := img.Open(); err == nil {
					io.Copy(io.Discard, rc)
					rc.Close()
				}
			}
		}
		var b bytes.Buffer
		if err := md.Render(&b, doc, md.Options{}); err != nil {
			t.Fatal(err)
		}
		if _, err := json.Marshal(doc); err != nil {
			t.Fatal(fmt.Errorf("json: %w", err))
		}
	})
}
