package md

import (
	"fmt"
	"html"
	"strings"

	"github.com/spro1/hwpkit"
)

// Cell addresses and spans come straight from the file, so grids are bounded:
// per table, across one render, and in how much repetition GFM may add.
const (
	maxGridCells   = 1 << 20
	maxRenderCells = 1 << 22
	minGFMBudget   = 1 << 20 // bytes of repeated cell text always allowed
)

func (r *renderer) table(t *hwpkit.Table) (string, error) {
	grid := r.layout(t)
	var out string
	var err error
	if grid != nil && (r.o.Tables == TablesGFM || simple(t, grid)) && gfmSizeOK(t, grid) {
		out = r.gfm(grid)
	} else {
		r.tableNotes = nil
		if out, err = r.html(t); err == nil {
			out, err = r.appendTableNotes(out)
		}
	}
	if err != nil {
		return "", err
	}
	if c := r.runs(t.Caption); strings.TrimSpace(c) != "" {
		out += "\n\n" + escapeLineStarts(c)
	}
	return out, nil
}

// layout places cells on a grid, repeating merged cells over their span.
// It returns nil (render as HTML) for an empty, absurdly large or mostly
// empty table: a single cell at row 1000 must not cost a million slots.
func (r *renderer) layout(t *hwpkit.Table) [][]*hwpkit.Cell {
	nr, nc, area := 0, 0, 0
	for _, row := range t.Rows {
		for _, c := range row {
			if c.Row < 0 || c.Col < 0 || c.Row > maxGridCells || c.Col > maxGridCells ||
				c.RowSpan > maxGridCells || c.ColSpan > maxGridCells {
				return nil
			}
			// overlapping spans can cost far more than the grid itself
			if area += c.RowSpan * c.ColSpan; area > maxGridCells {
				return nil
			}
			nr, nc = max(nr, c.Row+c.RowSpan), max(nc, c.Col+c.ColSpan)
		}
	}
	if nr <= 0 || nc <= 0 || nr > maxGridCells || nc > maxGridCells || nr*nc > maxGridCells {
		return nil
	}
	if nr*nc > 2*area+64 || r.gridCells+nr*nc > maxRenderCells {
		return nil
	}
	r.gridCells += nr * nc
	grid := make([][]*hwpkit.Cell, nr)
	for i := range grid {
		grid[i] = make([]*hwpkit.Cell, nc)
	}
	for _, row := range t.Rows {
		for _, c := range row {
			for i := c.Row; i < c.Row+c.RowSpan; i++ {
				for j := c.Col; j < c.Col+c.ColSpan; j++ {
					grid[i][j] = c
				}
			}
		}
	}
	return grid
}

// simple reports whether GFM can express the table exactly:
// no merges, no holes, and only paragraphs inside cells.
func simple(t *hwpkit.Table, grid [][]*hwpkit.Cell) bool {
	for _, row := range grid {
		for _, c := range row {
			if c == nil || c.RowSpan != 1 || c.ColSpan != 1 {
				return false
			}
			for _, b := range c.Blocks {
				if _, ok := b.(*hwpkit.Paragraph); !ok {
					return false
				}
			}
		}
	}
	return true
}

// gfmSizeOK refuses GFM when repeating merged cells would multiply the
// output far beyond the table's own text.
func gfmSizeOK(t *hwpkit.Table, grid [][]*hwpkit.Cell) bool {
	size := map[*hwpkit.Cell]int{}
	unique := 0
	for _, row := range t.Rows {
		for _, c := range row {
			size[c] = len(c.Text())
			unique += size[c]
		}
	}
	total := 0
	for _, row := range grid {
		for _, c := range row {
			total += size[c]
		}
	}
	return total <= max(minGFMBudget, 4*unique)
}

func (r *renderer) gfm(grid [][]*hwpkit.Cell) string {
	var b strings.Builder
	// render each cell once: repeats must not re-render it or re-register its notes
	done := map[*hwpkit.Cell]string{}
	for i, row := range grid {
		b.WriteString("|")
		for _, c := range row {
			s, ok := done[c]
			if !ok {
				s = r.gfmCell(c)
				done[c] = s
			}
			b.WriteString(" " + s + " |")
		}
		b.WriteString("\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat(" --- |", len(row)) + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (r *renderer) gfmCell(c *hwpkit.Cell) string {
	if c == nil {
		return ""
	}
	var parts []string
	for _, b := range c.Blocks {
		p, ok := b.(*hwpkit.Paragraph)
		if !ok {
			// TablesGFM with nested blocks: flatten to plain text
			return strings.NewReplacer("\n", "<br>", "\t", " ").Replace(escape(c.Text()))
		}
		if s := r.runs(p.Runs); s != "" {
			parts = append(parts, strings.ReplaceAll(s, "\\\n", "<br>"))
		}
	}
	return strings.Join(parts, "<br>")
}

func (r *renderer) html(t *hwpkit.Table) (string, error) {
	var b strings.Builder
	b.WriteString("<table>\n")
	for _, row := range t.Rows {
		b.WriteString("<tr>")
		for _, c := range row {
			b.WriteString("<td")
			if c.RowSpan > 1 {
				fmt.Fprintf(&b, ` rowspan="%d"`, c.RowSpan)
			}
			if c.ColSpan > 1 {
				fmt.Fprintf(&b, ` colspan="%d"`, c.ColSpan)
			}
			b.WriteString(">")
			s, err := r.htmlBlocks(c.Blocks)
			if err != nil {
				return "", err
			}
			b.WriteString(s)
			b.WriteString("</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</table>")
	return b.String(), nil
}

// appendTableNotes lists the notes referenced as <sup>[k]</sup> inside an
// HTML table right after it.
func (r *renderer) appendTableNotes(out string) (string, error) {
	notes := r.tableNotes
	r.tableNotes = nil
	for k, n := range notes {
		r.listDepth = -1
		body, err := r.blocks(n.Blocks, " ")
		if err != nil {
			return "", err
		}
		out += fmt.Sprintf("\n\n\\[%d\\] %s", k+1, body)
	}
	return out, nil
}

func (r *renderer) htmlBlocks(bs []hwpkit.Block) (string, error) {
	var parts []string
	for _, blk := range bs {
		var s string
		switch v := blk.(type) {
		case *hwpkit.Paragraph:
			s = r.htmlRuns(v.Runs)
		case *hwpkit.Table:
			var err error
			if s, err = r.html(v); err != nil {
				return "", err
			}
			if c := r.htmlRuns(v.Caption); c != "" {
				s += c
			}
			s = strings.ReplaceAll(s, "\n", "")
		case *hwpkit.Image:
			link, err := r.imageLink(v)
			if err != nil {
				return "", err
			}
			if link == "" {
				s = html.EscapeString("[이미지: " + v.Name + "]")
			} else {
				s = fmt.Sprintf(`<img src="%s" alt="%s">`, html.EscapeString(link), html.EscapeString(v.Alt))
			}
		case *hwpkit.Equation:
			s = "<code>" + html.EscapeString(v.Script) + "</code>"
		case *hwpkit.Unknown:
			s = unknownComment(v)
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "<br>"), nil
}

func (r *renderer) htmlRuns(rs []hwpkit.Run) string {
	var b strings.Builder
	for _, run := range rs {
		if run.Note != nil {
			r.tableNotes = append(r.tableNotes, run.Note)
			fmt.Fprintf(&b, "<sup>[%d]</sup>", len(r.tableNotes))
			continue
		}
		s := strings.ReplaceAll(html.EscapeString(run.Text), "\n", "<br>")
		if s == "" {
			continue
		}
		for _, tag := range []struct {
			on   bool
			name string
		}{{run.Sub, "sub"}, {run.Sup, "sup"}, {run.Underline, "u"}, {run.Strike, "s"}, {run.Italic, "i"}, {run.Bold, "b"}} {
			if tag.on {
				s = "<" + tag.name + ">" + s + "</" + tag.name + ">"
			}
		}
		if u := safeURL(run.Link); u != "" {
			s = `<a href="` + html.EscapeString(u) + `">` + s + "</a>"
		}
		b.WriteString(s)
	}
	return strings.TrimSuffix(strings.TrimSpace(b.String()), "<br>")
}
