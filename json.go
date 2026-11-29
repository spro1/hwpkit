package hwpkit

import (
	"encoding/json"
	"fmt"
)

// jBlock is the JSON form of every block kind, told apart by Type.
type jBlock struct {
	Type      string    `json:"type"`
	ID        string    `json:"id,omitempty"` // "s<section>/b<index>", body blocks only
	Level     int       `json:"level,omitempty"`
	List      *ListInfo `json:"list,omitempty"`
	Runs      []Run     `json:"runs,omitempty"`
	Rows      [][]*Cell `json:"rows,omitempty"`
	Caption   []Run     `json:"caption,omitempty"`
	Name      string    `json:"name,omitempty"`
	MediaType string    `json:"mediaType,omitempty"`
	Alt       string    `json:"alt,omitempty"`
	Script    string    `json:"script,omitempty"`
	CtrlID    string    `json:"ctrlId,omitempty"`
}

func jBlocks(bs []Block, section int) []jBlock {
	out := make([]jBlock, 0, len(bs))
	for i, b := range bs {
		j := jBlock{}
		if section >= 0 {
			j.ID = fmt.Sprintf("s%d/b%d", section, i)
		}
		switch v := b.(type) {
		case *Paragraph:
			j.Type, j.Level, j.List, j.Runs = "paragraph", v.Level, v.List, v.Runs
		case *Table:
			j.Type, j.Rows, j.Caption = "table", v.Rows, v.Caption
		case *Image:
			j.Type, j.Name, j.MediaType, j.Alt = "image", v.Name, v.MediaType, v.Alt
		case *Equation:
			j.Type, j.Script = "equation", v.Script
		case *Unknown:
			j.Type, j.CtrlID = "unknown", v.CtrlID
		}
		out = append(out, j)
	}
	return out
}

// MarshalJSON writes the document model; body blocks carry an id usable as a source location.
func (d *Document) MarshalJSON() ([]byte, error) {
	type jSection struct {
		Header []jBlock `json:"header,omitempty"`
		Footer []jBlock `json:"footer,omitempty"`
		Body   []jBlock `json:"body"`
	}
	secs := make([]jSection, len(d.Sections))
	for i, s := range d.Sections {
		secs[i] = jSection{jBlocks(s.Header, -1), jBlocks(s.Footer, -1), jBlocks(s.Body, i)}
	}
	return json.Marshal(struct {
		Meta     Meta       `json:"meta"`
		Sections []jSection `json:"sections"`
	}{d.Meta, secs})
}

func (c *Cell) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Row     int      `json:"row"`
		Col     int      `json:"col"`
		RowSpan int      `json:"rowSpan"`
		ColSpan int      `json:"colSpan"`
		Blocks  []jBlock `json:"blocks"`
	}{c.Row, c.Col, c.RowSpan, c.ColSpan, jBlocks(c.Blocks, -1)})
}

func (n *Note) MarshalJSON() ([]byte, error) {
	kind := "footnote"
	if n.Kind == Endnote {
		kind = "endnote"
	}
	return json.Marshal(struct {
		Kind   string   `json:"kind"`
		Blocks []jBlock `json:"blocks"`
	}{kind, jBlocks(n.Blocks, -1)})
}
