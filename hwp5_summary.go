package hwpkit

import (
	"time"
	"unicode/utf16"
)

// summary fills title, author and creation time from the OLE property set
// "\x05HwpSummaryInformation". Metadata is optional, so any damage here is
// ignored rather than failing the document.
func (p *hwp5) summary(meta *Meta) {
	b, err := p.c.stream("\x05HwpSummaryInformation")
	if err != nil || len(b) < 48 {
		return
	}
	off := int64(le.Uint32(b[44:]))
	if off+8 > int64(len(b)) {
		return
	}
	sec := b[off:]
	count := int64(le.Uint32(sec[4:]))
	if 8+8*count > int64(len(sec)) {
		return
	}
	for i := int64(0); i < count; i++ {
		id := le.Uint32(sec[8+8*i:])
		v := propValue(sec, int64(le.Uint32(sec[12+8*i:])))
		switch id {
		case 2:
			meta.Title = v
		case 4:
			meta.Author = v
		case 12:
			meta.Created = v
		}
	}
}

// propValue decodes a VT_LPWSTR (0x1F) or VT_FILETIME (0x40) property at o.
func propValue(sec []byte, o int64) string {
	if o < 0 || o+8 > int64(len(sec)) {
		return ""
	}
	switch le.Uint32(sec[o:]) {
	case 0x1F:
		n := int64(le.Uint32(sec[o+4:]))
		if n < 0 || o+8+2*n > int64(len(sec)) {
			return ""
		}
		u := make([]uint16, 0, n)
		for k := int64(0); k < n; k++ {
			if c := le.Uint16(sec[o+8+2*k:]); c != 0 {
				u = append(u, c)
			}
		}
		return string(utf16.Decode(u))
	case 0x40:
		if o+12 > int64(len(sec)) {
			return ""
		}
		ft := int64(le.Uint64(sec[o+4:]))
		if ft <= 0 {
			return ""
		}
		// FILETIME counts 100 ns since 1601-01-01
		const epochDiff = 11644473600
		return time.Unix(ft/1e7-epochDiff, ft%1e7*100).UTC().Format(time.RFC3339)
	}
	return ""
}
