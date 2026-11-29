package hwpkit

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type hwpxPkg struct {
	files  map[string]*zip.File
	items  map[string]hpfItem // manifest id -> item
	budget *budget            // parsing
	images *budget            // all Image.Open calls of this document together
	lim    Limits
}

type hpfItem struct{ href, mediaType string }

var (
	sectionName = regexp.MustCompile(`^Contents/section(\d+)\.xml$`)
	xmlVersion  = regexp.MustCompile(`xmlVersion="([^"]*)"`)
)

func openHWPX(r io.ReaderAt, size int64, lim Limits) (*Document, error) {
	zr, err := zip.NewReader(r, size)
	// entry names are only looked up, never used as paths, so insecure names are harmless here
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, fmt.Errorf("%w: zip: %v", ErrMalformed, err)
	}
	p := &hwpxPkg{files: map[string]*zip.File{}, items: map[string]hpfItem{}, budget: newBudget(lim.MaxDecompressed), images: newBudget(lim.MaxDecompressed), lim: lim}
	for _, f := range zr.File {
		p.files[f.Name] = f
	}
	mime, _ := p.readSmall("mimetype")
	if strings.TrimSpace(mime) != "application/hwp+zip" && p.files["Contents/content.hpf"] == nil {
		return nil, ErrNotHWP
	}
	if m, err := p.readSmall("META-INF/manifest.xml"); err == nil && strings.Contains(m, "encryption-data") {
		return nil, ErrEncrypted
	}

	doc := &Document{Meta: Meta{Format: "HWPX"}}
	spine, err := p.readHPF(&doc.Meta)
	if err != nil {
		return nil, err
	}
	if v, err := p.readSmall("version.xml"); err == nil {
		if m := xmlVersion.FindStringSubmatch(v); m != nil {
			doc.Meta.Version = m[1]
		}
	}

	h := newHeader()
	if f := p.files["Contents/header.xml"]; f != nil {
		if err := p.withXML(f, h.parse); err != nil {
			return nil, err
		}
	}

	for _, name := range p.sectionFiles(spine) {
		sp := &secParser{pkg: p, h: h}
		if err := p.withXML(p.files[name], sp.parse); err != nil {
			return nil, err
		}
		doc.Sections = append(doc.Sections, &sp.sec)
	}
	return doc, nil
}

// sectionFiles lists section XML files in reading order: the spine if it
// names any, otherwise every Contents/sectionN.xml by number.
func (p *hwpxPkg) sectionFiles(spine []string) []string {
	var out []string
	for _, id := range spine {
		if it, ok := p.items[id]; ok && sectionName.MatchString(it.href) && p.files[it.href] != nil {
			out = append(out, it.href)
		}
	}
	if len(out) > 0 {
		return out
	}
	for name := range p.files {
		if sectionName.MatchString(name) {
			out = append(out, name)
		}
	}
	num := func(s string) int { n, _ := strconv.Atoi(sectionName.FindStringSubmatch(s)[1]); return n }
	sort.Slice(out, func(i, j int) bool { return num(out[i]) < num(out[j]) })
	return out
}

func (p *hwpxPkg) open(f *zip.File) (io.ReadCloser, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrMalformed, f.Name, err)
	}
	return struct {
		io.Reader
		io.Closer
	}{p.budget.reader(rc), rc}, nil
}

// readSmall reads a small package file (mimetype, manifest, version).
func (p *hwpxPkg) readSmall(name string) (string, error) {
	f := p.files[name]
	if f == nil {
		return "", errors.New("missing")
	}
	rc, err := p.open(f)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, 1<<20))
	return string(b), err
}

func (p *hwpxPkg) withXML(f *zip.File, fn func(*xml.Decoder) error) error {
	rc, err := p.open(f)
	if err != nil {
		return err
	}
	defer rc.Close()
	err = fn(xml.NewDecoder(rc))
	if err != nil && !errors.Is(err, ErrLimit) && !errors.Is(err, ErrMalformed) {
		err = fmt.Errorf("%w: %s: %v", ErrMalformed, f.Name, err)
	}
	return err
}

// readHPF reads metadata and the manifest from Contents/content.hpf and
// returns the spine (item ids in reading order).
func (p *hwpxPkg) readHPF(meta *Meta) ([]string, error) {
	f := p.files["Contents/content.hpf"]
	if f == nil {
		return nil, nil
	}
	var spine []string
	err := p.withXML(f, func(d *xml.Decoder) error {
		var inTitle bool
		var metaName string
		var title, author, created strings.Builder
		defer func() { meta.Title, meta.Author, meta.Created = title.String(), author.String(), created.String() }()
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
				case "title":
					inTitle = true
				case "meta":
					metaName = attr(t, "name")
				case "item":
					p.items[attr(t, "id")] = hpfItem{attr(t, "href"), attr(t, "media-type")}
				case "itemref":
					spine = append(spine, attr(t, "idref"))
				}
			case xml.EndElement:
				inTitle, metaName = false, ""
			case xml.CharData:
				s := strings.TrimSpace(string(t))
				switch {
				case inTitle:
					title.WriteString(s)
				case metaName == "creator":
					author.WriteString(s)
				case metaName == "CreatedDate":
					created.WriteString(s)
				}
			}
		}
	})
	return spine, err
}

// image builds an Image for a manifest id; nil if the id is unknown.
func (p *hwpxPkg) image(id string) *Image {
	it, ok := p.items[id]
	if !ok {
		return nil
	}
	f := p.files[it.href]
	img := &Image{Name: path.Base(it.href), MediaType: it.mediaType}
	if f != nil {
		img.open = func() (io.ReadCloser, error) {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("%w: image %s: %v", ErrMalformed, f.Name, err)
			}
			return struct {
				io.Reader
				io.Closer
			}{p.images.reader(rc), rc}, nil
		}
	}
	return img
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func attrInt(se xml.StartElement, local string) int {
	n, _ := strconv.Atoi(attr(se, local))
	return n
}
