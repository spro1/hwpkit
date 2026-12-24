// Package md renders a hwpkit.Document as GitHub-flavored Markdown.
package md

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spro1/hwpkit"
)

// TableMode selects how tables with merged cells or nested blocks are written.
type TableMode int

const (
	TablesAuto TableMode = iota // HTML <table> when GFM cannot express the table
	TablesGFM                   // always GFM; merged values are repeated, nested blocks flattened
)

// Options controls rendering.
type Options struct {
	Tables       TableMode
	AssetDir     string // save images here; empty writes "[이미지: name]" placeholders
	AssetPrefix  string // link prefix for saved images; defaults to AssetDir
	HeaderFooter bool   // include section headers and footers
}

type renderer struct {
	o     Options
	notes []*hwpkit.Note
	saved map[string]string // image name -> link
	used  map[string]bool   // asset file names taken

	listDepth int // depth of the list item just written, -1 after any other block
	gridCells int // table grid slots built so far in this render

	// Notes referenced inside HTML tables, where "[^n]" does not work; they
	// are listed right after the table.
	tableNotes []*hwpkit.Note
}

// Render writes doc as Markdown.
func Render(w io.Writer, doc *hwpkit.Document, o Options) error {
	r := &renderer{o: o, saved: map[string]string{}, used: map[string]bool{}, listDepth: -1}
	var parts []string
	add := func(bs []hwpkit.Block) error {
		for _, b := range bs {
			s, err := r.block(b)
			if err != nil {
				return err
			}
			if s != "" {
				parts = append(parts, s)
			}
		}
		return nil
	}
	for _, s := range doc.Sections {
		if o.HeaderFooter {
			if err := add(s.Header); err != nil {
				return err
			}
		}
		if err := add(s.Body); err != nil {
			return err
		}
		if o.HeaderFooter {
			if err := add(s.Footer); err != nil {
				return err
			}
		}
	}
	// notes may contain notes, so the list can grow while we walk it
	for i := 0; i < len(r.notes); i++ {
		r.listDepth = -1 // a note starts fresh; body list depth must not leak in
		body, err := r.blocks(r.notes[i].Blocks, "\n\n")
		if err != nil {
			return err
		}
		parts = append(parts, fmt.Sprintf("[^%d]: %s", i+1, strings.ReplaceAll(strings.ReplaceAll(body, "\n", "\n    "), "\n    \n", "\n\n")))
	}
	out := strings.Join(parts, "\n\n")
	if out != "" {
		out += "\n"
	}
	_, err := io.WriteString(w, out)
	return err
}

func (r *renderer) blocks(bs []hwpkit.Block, sep string) (string, error) {
	var parts []string
	for _, b := range bs {
		s, err := r.block(b)
		if err != nil {
			return "", err
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, sep), nil
}

func (r *renderer) block(b hwpkit.Block) (string, error) {
	prev := r.listDepth
	r.listDepth = -1
	switch v := b.(type) {
	case *hwpkit.Paragraph:
		s := r.paragraph(v, prev)
		if s == "" {
			r.listDepth = prev // an empty paragraph does not break a list
		}
		return s, nil
	case *hwpkit.Table:
		return r.table(v)
	case *hwpkit.Image:
		return r.image(v)
	case *hwpkit.Equation:
		return codeSpan(v.Script), nil
	case *hwpkit.Unknown:
		return unknownComment(v), nil
	}
	return "", nil
}

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9 $%_.]`)

// unknownComment marks an uninterpreted control. The id comes from the
// file, so only harmless characters may reach the HTML comment.
func unknownComment(u *hwpkit.Unknown) string {
	return "<!-- hwpkit: unsupported control '" + unsafeID.ReplaceAllString(u.CtrlID, "?") + "' -->"
}

// safeURL returns the link if its scheme is safe, or "" to drop it. Links
// come from the document, so scripts (javascript:, data:) are refused.
// The result still needs mdDest or html.EscapeString for its context.
func safeURL(raw string) string {
	if raw == "" { // most runs have no link
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "", "http", "https", "mailto", "ftp":
	default:
		return ""
	}
	return u.String()
}

// mdDest escapes a URL for a Markdown link destination: characters that
// would end the link or a GFM table cell are percent-encoded, and "&" is
// written as "&amp;" because renderers decode entities there
// ("javascript&colon;" must not turn into a scheme).
func mdDest(u string) string { return destEscaper.Replace(u) }

var destEscaper = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", "|", "%7C", "&", "&amp;")

func (r *renderer) paragraph(p *hwpkit.Paragraph, prevDepth int) string {
	text := r.runs(p.Runs)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	switch {
	case p.Level >= 1 && p.Level <= 6:
		h := strings.TrimSpace(strings.ReplaceAll(text, "\\\n", " "))
		if strings.HasSuffix(h, "#") { // " #" at the end would be read as a closing sequence
			h = h[:len(h)-1] + `\#`
		}
		return strings.Repeat("#", p.Level) + " " + h
	case p.Level >= 7:
		return "**" + escapeLineStarts(strings.TrimSpace(text)) + "**"
	case p.List != nil:
		marker := "- "
		if p.List.Ordered {
			marker = "1. "
		}
		// A deeper item with no parent item would be read as a code block, so
		// depth may grow by one at most. Three spaces nest under "- " and "1. ".
		d := min(p.List.Depth, prevDepth+1)
		r.listDepth = d
		indent := strings.Repeat("   ", d)
		return indent + marker + strings.ReplaceAll(escapeLineStarts(text), "\n", "\n"+indent+"   ")
	}
	return escapeLineStarts(text)
}

// runs renders inline text; paragraph line breaks become backslash hard breaks.
func (r *renderer) runs(rs []hwpkit.Run) string {
	var b strings.Builder
	for i, run := range rs {
		if run.Note != nil {
			r.notes = append(r.notes, run.Note)
			fmt.Fprintf(&b, "[^%d]", len(r.notes))
			continue
		}
		piece := inline(run, emphasisAsHTML(rs, i))
		if s := b.String(); strings.HasPrefix(piece, "[") && strings.HasSuffix(s, "!") {
			// "!" right before a link would turn it into an image
			b.Reset()
			b.WriteString(s[:len(s)-1] + `\!`)
		}
		b.WriteString(piece)
	}
	// \r is a line ending to CommonMark too; models from other sources may carry it
	s := lineEnds.Replace(b.String())
	return strings.ReplaceAll(strings.Trim(s, "\n"), "\n", "\\\n")
}

func hasEmphasis(r hwpkit.Run) bool { return r.Bold || r.Italic || r.Strike }

func isPunct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// emphasisAsHTML reports whether run i must use <strong>/<em>/<del> instead
// of * delimiters. CommonMark ignores a delimiter that sits between a letter
// and punctuation ("**(주의)**다음"), and two emphasised runs that touch
// would merge their delimiters ("**a****b**").
func emphasisAsHTML(rs []hwpkit.Run, i int) bool {
	run := rs[i]
	core := strings.TrimSpace(run.Text)
	if !hasEmphasis(run) || core == "" {
		return false
	}
	// The character just outside each delimiter: the run's own outer space,
	// else the neighbouring run's edge (0 at the paragraph's edge).
	var before, after rune
	switch {
	case core != run.Text && unicode.IsSpace(firstRune(run.Text)):
		before = ' '
	case i > 0:
		before = lastRune(rs[i-1].Text)
	}
	switch {
	case core != run.Text && unicode.IsSpace(lastRune(run.Text)):
		after = ' '
	case i+1 < len(rs):
		after = firstRune(rs[i+1].Text)
	}
	letter := func(r rune) bool { return r != 0 && !unicode.IsSpace(r) && !isPunct(r) }
	// punctuation inside the delimiter next to a letter outside it breaks flanking
	if isPunct(firstRune(core)) && letter(before) || isPunct(lastRune(core)) && letter(after) {
		return true
	}
	touches := func(a, b hwpkit.Run) bool { // a directly followed by b, no space between
		return a.Note == nil && b.Note == nil && hasEmphasis(a) && hasEmphasis(b) &&
			a.Text != "" && b.Text != "" && !unicode.IsSpace(lastRune(a.Text)) && !unicode.IsSpace(firstRune(b.Text))
	}
	return i > 0 && touches(rs[i-1], run) || i+1 < len(rs) && touches(run, rs[i+1])
}

func firstRune(s string) rune { r, _ := utf8.DecodeRuneInString(s); return r }
func lastRune(s string) rune  { r, _ := utf8.DecodeLastRuneInString(s); return r }

func inline(run hwpkit.Run, asHTML bool) string {
	// emphasis delimiters must touch non-space text, so keep outer spaces outside
	core := strings.TrimSpace(run.Text)
	if core == "" {
		return run.Text
	}
	i := strings.Index(run.Text, core)
	lead, trail := run.Text[:i], run.Text[i+len(core):]
	s := escape(core)
	if run.Sub {
		s = "<sub>" + s + "</sub>"
	}
	if run.Sup {
		s = "<sup>" + s + "</sup>"
	}
	if run.Underline {
		s = "<u>" + s + "</u>"
	}
	wrap := func(on bool, md, tag string) {
		switch {
		case !on:
		case asHTML:
			s = "<" + tag + ">" + s + "</" + tag + ">"
		default:
			s = md + s + md
		}
	}
	wrap(run.Strike, "~~", "del")
	wrap(run.Italic, "*", "em")
	wrap(run.Bold, "**", "strong")
	if u := safeURL(run.Link); u != "" {
		s = "[" + s + "](" + mdDest(u) + ")"
	}
	return lead + s + trail
}

// Built once: making a Replacer costs far more than using it.
var (
	lineEnds   = strings.NewReplacer("\r\n", "\n", "\r", "\n")
	oneLine    = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
	cellBreaks = strings.NewReplacer("\n", "<br>", "\t", " ")
)

var mdEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`,
	`<`, `\<`, `>`, `\>`, `|`, `\|`, "`", "\\`", `~`, `\~`, `&`, `\&`)

func escape(s string) string { return mdEscaper.Replace(s) }

var orderedStart = regexp.MustCompile(`^(\d+)([.)])`)

// escapeLineStarts keeps body text from turning into headings, lists or
// code blocks. Leading indentation is dropped: four spaces would mean code.
func escapeLineStarts(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		t := strings.TrimLeft(l, " \t")
		switch {
		case t == "":
		case strings.ContainsAny(t[:1], "#-+="):
			t = `\` + t
		case orderedStart.MatchString(t):
			t = orderedStart.ReplaceAllString(t, `$1\$2`)
		}
		lines[i] = t
	}
	return strings.Join(lines, "\n")
}

// codeSpan wraps s in enough backticks; Hangul equation scripts use ` as a space.
func codeSpan(s string) string {
	// any line ending would let the span end and raw HTML begin
	s = oneLine.Replace(s)
	longest, cur := 0, 0
	for _, c := range s {
		if c == '`' {
			cur++
			longest = max(longest, cur)
		} else {
			cur = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if longest > 0 {
		return fence + " " + s + " " + fence
	}
	return fence + s + fence
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func (r *renderer) image(img *hwpkit.Image) (string, error) {
	link, err := r.imageLink(img)
	if err != nil || link == "" {
		return "[이미지: " + escape(img.Name) + "]", err
	}
	return "![" + escape(img.Alt) + "](" + mdDest(link) + ")", nil
}

// imageLink saves the image once and returns its link, or "" when images
// are not being saved or the file has no data for it.
func (r *renderer) imageLink(img *hwpkit.Image) (string, error) {
	if r.o.AssetDir == "" || !img.HasData() {
		return "", nil
	}
	if link, ok := r.saved[img.Name]; ok {
		return link, nil
	}
	link, err := r.save(img)
	if err != nil {
		return "", err
	}
	r.saved[img.Name] = link
	return link, nil
}

// save writes the image under AssetDir. The name comes from the file, so it
// is sanitized and checked to stay inside AssetDir.
func (r *renderer) save(img *hwpkit.Image) (string, error) {
	name := unsafeName.ReplaceAllString(filepath.Base(filepath.FromSlash(img.Name)), "_")
	if strings.Trim(name, ".") == "" {
		name = "image"
	}
	dir, err := filepath.Abs(r.o.AssetDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	src, err := img.Open()
	if err != nil {
		return "", fmt.Errorf("md: image %s: %w", img.Name, err)
	}
	defer src.Close()

	// Never overwrite: a file already in AssetDir (or a link placed there)
	// keeps its content and the image takes the next free name.
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	var f *os.File
	var dst string
	for n := 1; f == nil; n++ {
		if n > 1 {
			name = fmt.Sprintf("%s-%d%s", stem, n, ext)
		}
		if n > 10000 {
			return "", fmt.Errorf("md: no free file name for image %s", img.Name)
		}
		if r.used[name] {
			continue
		}
		dst = filepath.Join(dir, name)
		if rel, err := filepath.Rel(dir, dst); err != nil || rel != name {
			return "", fmt.Errorf("md: refusing image path %q outside asset dir", img.Name)
		}
		f, err = os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	r.used[name] = true
	if _, err := io.Copy(f, src); err != nil {
		f.Close()
		os.Remove(dst)
		return "", fmt.Errorf("md: image %s: %w", img.Name, err)
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	prefix := r.o.AssetPrefix
	if prefix == "" {
		prefix = filepath.ToSlash(r.o.AssetDir)
	}
	return path.Join(prefix, name), nil
}
