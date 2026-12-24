// Command hwpkit converts HWP 5.0 and HWPX documents to Markdown, JSON or text.
//
// 본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spro1/hwpkit"
	"github.com/spro1/hwpkit/md"
)

const usage = `usage:
  hwpkit md   <file> [-o out] [--assets dir] [--tables auto|gfm] [--header-footer]
  hwpkit json <file> [-o out]
  hwpkit text <file> [-o out]
  hwpkit info <file>

본 제품은 한글과컴퓨터의 한/글 문서 파일(.hwp) 공개 문서를 참고하여 개발하였습니다.
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "output file (default stdout)")
	var assets, tables *string
	var hf *bool
	switch cmd {
	case "md":
		assets = fs.String("assets", "", "directory to save images into")
		tables = fs.String("tables", "auto", "merged tables: auto (HTML) or gfm")
		hf = fs.Bool("header-footer", false, "include headers and footers")
	case "json", "text", "info":
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	// accept flags both before and after the file name
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) < 1 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	file := rest[0]
	if err := fs.Parse(rest[1:]); err != nil || fs.NArg() > 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}

	// Check every option before touching the output file: a usage error must
	// not truncate an existing file.
	var o md.Options
	if cmd == "md" {
		o = md.Options{AssetDir: *assets, HeaderFooter: *hf}
		switch *tables {
		case "auto":
		case "gfm":
			o.Tables = md.TablesGFM
		default:
			fmt.Fprintln(stderr, "hwpkit: --tables must be auto or gfm")
			return 2
		}
		// image links must resolve from where the Markdown file lives
		if *assets != "" && *out != "" {
			if rel, err := filepath.Rel(filepath.Dir(*out), *assets); err == nil {
				o.AssetPrefix = filepath.ToSlash(rel)
			}
		}
	}

	doc, err := hwpkit.OpenFile(file)
	if err != nil {
		fail(stderr, err)
		return 1
	}

	w := stdout
	var f *os.File
	var mode os.FileMode
	failed := false
	if *out != "" {
		// Written next to the output and renamed on success: a failed render must not
		// leave an existing file empty or half written.
		// Anything else is written directly, as before: a device or symlink (/dev/null), a new
		// file (so the umask applies), or a directory we cannot create a temporary file in.
		fi, lerr := os.Lstat(*out)
		if lerr == nil && fi.Mode().IsRegular() {
			if f, err = os.CreateTemp(filepath.Dir(*out), ".hwpkit-*"); err == nil {
				mode = fi.Mode().Perm()   // keep the existing file's permissions
				defer os.Remove(f.Name()) // no-op after the rename
			}
		}
		if f == nil {
			if f, err = os.Create(*out); err == nil && lerr != nil {
				defer func() {
					if failed {
						os.Remove(*out) // a new file must not stay half written
					}
				}()
			}
		}
		if err != nil {
			fail(stderr, err)
			return 1
		}
		w = f
	}

	switch cmd {
	case "md":
		err = md.Render(w, doc, o)
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		err = enc.Encode(doc)
	case "text":
		err = doc.WriteText(w)
	case "info":
		err = info(w, doc)
	}
	if f != nil {
		// a failed close can mean the output never reached the disk
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && f.Name() != *out {
			if err = os.Chmod(f.Name(), mode); err == nil { // CreateTemp makes it 0600
				err = os.Rename(f.Name(), *out)
			}
		}
	}
	if err != nil {
		failed = true
		fail(stderr, err)
		return 1
	}
	return 0
}

// fail prints err once with the "hwpkit:" prefix library errors may already carry.
func fail(w io.Writer, err error) {
	fmt.Fprintln(w, "hwpkit:", strings.TrimPrefix(err.Error(), "hwpkit: "))
}

func info(w io.Writer, doc *hwpkit.Document) error {
	var paras, tables, images int
	var walk func([]hwpkit.Block)
	walk = func(bs []hwpkit.Block) {
		for _, b := range bs {
			switch v := b.(type) {
			case *hwpkit.Paragraph:
				paras++
				for _, r := range v.Runs {
					if r.Note != nil {
						walk(r.Note.Blocks)
					}
				}
			case *hwpkit.Table:
				tables++
				for _, row := range v.Rows {
					for _, c := range row {
						walk(c.Blocks)
					}
				}
			case *hwpkit.Image:
				images++
			}
		}
	}
	walk(doc.Blocks())
	m := doc.Meta
	_, err := fmt.Fprintf(w, "format: %s %s\ntitle: %s\nsections: %d  paragraphs: %d  tables: %d  images: %d\n",
		m.Format, m.Version, m.Title, len(doc.Sections), paras, tables, images)
	return err
}
