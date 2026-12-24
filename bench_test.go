package hwpkit_test

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/spro1/hwpkit/md"
)

// Synthetic large documents: testdata/tables repeated 2000 times, in both formats.
func benchDocs(b *testing.B) map[string][]byte {
	sec, err := os.ReadFile("testdata/tables/Contents/section0.xml")
	if err != nil {
		b.Fatal(err)
	}
	header, err := os.ReadFile("testdata/header.xml")
	if err != nil {
		b.Fatal(err)
	}
	start, end := bytes.Index(sec, []byte("<hp:p")), bytes.LastIndex(sec, []byte("</hs:sec>"))
	big := append([]byte{}, sec[:start]...)
	big = append(append(big, bytes.Repeat(sec[start:end], 2000)...), sec[end:]...)
	h5 := tablesHWP5()
	h5.Props = 1 // compressed
	h5.Sections[0] = bytes.Repeat(h5.Sections[0], 2000)
	return map[string][]byte{
		"hwpx": makeZip(b, map[string][]byte{"mimetype": []byte("application/hwp+zip"), "Contents/header.xml": header, "Contents/section0.xml": big}),
		"hwp5": h5.Bytes(),
	}
}

func BenchmarkOpen(b *testing.B) {
	for name, data := range benchDocs(b) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := open(b, data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkRender(b *testing.B) {
	doc, err := open(b, benchDocs(b)["hwp5"])
	if err != nil {
		b.Fatal(err)
	}
	b.Run("md", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if err := md.Render(io.Discard, doc, md.Options{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			doc.WriteText(io.Discard)
		}
	})
}
