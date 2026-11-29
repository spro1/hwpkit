package md

import (
	"fmt"
	"html"
	"strings"

	"hwpkit"
)

// maxGridCells bounds the grid built from cell addresses and spans, which
// come straight from the file.
const maxGridCells = 1 << 20

func (r *renderer) table(t *hwpkit.Table) (string, error) {
	grid := layout(t)
	var out string
	var err error
	if grid != nil && (r.o.Tables == TablesGFM || simple(t, grid)) {
		out = r.gfm(grid)
	} else {
		out, err = r.html(t)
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
// It returns nil for an empty or absurdly large table.
func layout(t *hwpkit.Table) [][]*hwpkit.Cell {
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

func (r *renderer) gfm(grid [][]*hwpkit.Cell) string {
	var b strings.Builder
	for i, row := range grid {
		b.WriteString("|")
		for _, c := range row {
			b.WriteString(" " + r.gfmCell(c) + " |")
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
			r.notes = append(r.notes, run.Note)
			fmt.Fprintf(&b, "<sup>%d</sup>", len(r.notes))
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
