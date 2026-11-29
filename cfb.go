package hwpkit

import (
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
)

// Read-only Compound File Binary (OLE2) reader, enough for HWP 5.0.
// Every count and chain read from the file is bounded by the file size.

const (
	cfbEndOfChain = 0xFFFFFFFE
	cfbFreeSect   = 0xFFFFFFFF
)

type cfbEntry struct {
	typ   byte // 1 storage, 2 stream, 5 root
	start uint32
	size  uint64
}

type cfb struct {
	r       io.ReaderAt
	size    int64
	secSize int64
	fat     []uint32
	miniFat []uint32
	mini    []byte // the mini stream (root entry data)
	entries map[string]cfbEntry
	cutoff  uint64
	budget  *budget // charged for every sector read while parsing
}

func cfbErr(format string, a ...any) error {
	return fmt.Errorf("%w: cfb: %s", ErrMalformed, fmt.Sprintf(format, a...))
}

func openCFB(r io.ReaderAt, size int64, b *budget) (*cfb, error) {
	h := make([]byte, 512)
	if _, err := r.ReadAt(h, 0); err != nil {
		return nil, cfbErr("short header")
	}
	le := binary.LittleEndian
	shift := le.Uint16(h[0x1E:])
	if shift != 9 && shift != 12 {
		return nil, cfbErr("sector shift %d", shift)
	}
	c := &cfb{r: r, size: size, secSize: 1 << shift, entries: map[string]cfbEntry{}, cutoff: uint64(le.Uint32(h[0x38:])), budget: b}
	if c.cutoff == 0 || c.cutoff > 1<<20 {
		c.cutoff = 4096
	}
	maxSectors := uint32(size/c.secSize + 1)

	// FAT sector list: 109 entries in the header, the rest in the DIFAT chain.
	nFat := le.Uint32(h[0x2C:])
	if nFat > maxSectors {
		return nil, cfbErr("%d FAT sectors in a %d-byte file", nFat, size)
	}
	var fatSecs []uint32
	for i := 0; i < 109 && uint32(len(fatSecs)) < nFat; i++ {
		fatSecs = append(fatSecs, le.Uint32(h[0x4C+4*i:]))
	}
	per := int(c.secSize/4) - 1
	for s, n := le.Uint32(h[0x44:]), 0; uint32(len(fatSecs)) < nFat && s < cfbEndOfChain-2; n++ {
		if uint32(n) > maxSectors {
			return nil, cfbErr("DIFAT loop")
		}
		b, err := c.sector(s)
		if err != nil {
			return nil, err
		}
		for i := 0; i < per && uint32(len(fatSecs)) < nFat; i++ {
			fatSecs = append(fatSecs, le.Uint32(b[4*i:]))
		}
		s = le.Uint32(b[4*per:])
	}
	for _, s := range fatSecs {
		b, err := c.sector(s)
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(b); i += 4 {
			c.fat = append(c.fat, le.Uint32(b[i:]))
		}
	}

	dir, err := c.chainBytes(le.Uint32(h[0x30:]), c.fat, c.sector, -1, b)
	if err != nil {
		return nil, err
	}
	if len(dir) < 128 {
		return nil, cfbErr("no directory")
	}
	miniFat, err := c.chainBytes(le.Uint32(h[0x3C:]), c.fat, c.sector, -1, b)
	if err != nil {
		return nil, err
	}
	for i := 0; i+4 <= len(miniFat); i += 4 {
		c.miniFat = append(c.miniFat, le.Uint32(miniFat[i:]))
	}

	type node struct {
		id     uint32
		prefix string
	}
	entry := func(id uint32) []byte { return dir[int(id)*128 : int(id)*128+128] }
	nEntries := uint32(len(dir) / 128)
	root := entry(0)
	c.mini, err = c.chainBytes(le.Uint32(root[116:]), c.fat, c.sector, int64(le.Uint64(root[120:])), b)
	if err != nil {
		return nil, err
	}

	// Walk the red-black sibling trees iteratively; visited breaks cycles.
	visited := map[uint32]bool{0: true}
	stack := []node{{le.Uint32(root[76:]), ""}}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.id >= nEntries || visited[n.id] {
			continue
		}
		visited[n.id] = true
		e := entry(n.id)
		nameLen := int(le.Uint16(e[64:]))
		if nameLen > 64 {
			nameLen = 64
		}
		u := make([]uint16, 0, 32)
		for i := 0; i+1 < nameLen; i += 2 {
			if v := le.Uint16(e[i:]); v != 0 {
				u = append(u, v)
			}
		}
		name := n.prefix + string(utf16.Decode(u))
		c.entries[name] = cfbEntry{typ: e[66], start: le.Uint32(e[116:]), size: le.Uint64(e[120:])}
		stack = append(stack, node{le.Uint32(e[68:]), n.prefix}, node{le.Uint32(e[72:]), n.prefix})
		if e[66] == 1 {
			stack = append(stack, node{le.Uint32(e[76:]), name + "/"})
		}
	}
	return c, nil
}

func (c *cfb) sector(n uint32) ([]byte, error) {
	off := (int64(n) + 1) * c.secSize
	if n >= cfbEndOfChain-3 || off+c.secSize > c.size {
		return nil, cfbErr("sector %d out of range", n)
	}
	b := make([]byte, c.secSize)
	if _, err := c.r.ReadAt(b, off); err != nil {
		return nil, cfbErr("read sector %d: %v", n, err)
	}
	return b, nil
}

func (c *cfb) readMini(n uint32) ([]byte, error) {
	off := int64(n) * 64
	if off+64 > int64(len(c.mini)) {
		return nil, cfbErr("mini sector %d out of range", n)
	}
	return c.mini[off : off+64], nil
}

// chainBytes follows a sector chain and returns its bytes, truncated to
// size when size >= 0. Revisiting a sector is a loop; every sector read is
// charged to b, so forged chains cannot allocate more than the budget.
func (c *cfb) chainBytes(start uint32, table []uint32, read func(uint32) ([]byte, error), size int64, b *budget) ([]byte, error) {
	var out []byte
	seen := map[uint32]bool{}
	for s := start; s != cfbEndOfChain && s != cfbFreeSect; s = table[s] {
		if int(s) >= len(table) || seen[s] {
			return nil, cfbErr("bad sector chain")
		}
		seen[s] = true
		if size >= 0 && int64(len(out)) >= size {
			break
		}
		chunk, err := read(s)
		if err != nil {
			return nil, err
		}
		if err := b.take(int64(len(chunk))); err != nil {
			return nil, fmt.Errorf("%w: cfb stream too large", err)
		}
		out = append(out, chunk...)
	}
	if size >= 0 {
		if int64(len(out)) < size {
			return nil, cfbErr("stream shorter than its size")
		}
		out = out[:size]
	}
	return out, nil
}

// stream returns the contents of the named stream ("BodyText/Section0"),
// charged to the parse budget.
func (c *cfb) stream(name string) ([]byte, error) { return c.read(name, c.budget) }

// read returns a stream charged to b.
func (c *cfb) read(name string, b *budget) ([]byte, error) {
	e, ok := c.entries[name]
	if !ok || e.typ != 2 {
		return nil, fmt.Errorf("%w: missing stream %s", ErrMalformed, name)
	}
	if e.size > uint64(b.left.Load()) {
		return nil, fmt.Errorf("%w: stream %s is %d bytes", ErrLimit, name, e.size)
	}
	if e.size < c.cutoff {
		return c.chainBytes(e.start, c.miniFat, c.readMini, int64(e.size), b)
	}
	return c.chainBytes(e.start, c.fat, c.sector, int64(e.size), b)
}
