package hwpkit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
)

var (
	ErrNotHWP             = errors.New("hwpkit: not an HWP/HWPX file")
	ErrUnsupportedVersion = errors.New("hwpkit: unsupported format version")
	ErrEncrypted          = errors.New("hwpkit: document is encrypted")
	ErrLimit              = errors.New("hwpkit: size or depth limit exceeded")
	ErrMalformed          = errors.New("hwpkit: malformed document")
)

// Limits bounds the resources a single untrusted file may consume.
type Limits struct {
	MaxFileSize     int64 // input size
	MaxDecompressed int64 // total decompressed bytes read while parsing
	MaxDepth        int   // nesting of tables, notes and cells
}

// DefaultLimits is used when no WithLimits option is given.
var DefaultLimits = Limits{MaxFileSize: 512 << 20, MaxDecompressed: 512 << 20, MaxDepth: 32}

// Option configures Open.
type Option func(*Limits)

// WithLimits replaces the default limits. Zero fields keep their defaults.
func WithLimits(l Limits) Option {
	return func(cur *Limits) {
		if l.MaxFileSize > 0 {
			cur.MaxFileSize = l.MaxFileSize
		}
		if l.MaxDecompressed > 0 {
			cur.MaxDecompressed = l.MaxDecompressed
		}
		if l.MaxDepth > 0 {
			cur.MaxDepth = l.MaxDepth
		}
	}
}

// recoverPanics is switched off by the fuzz test so that panics surface.
var recoverPanics = true

// OpenFile reads the whole file into memory and parses it.
// The format is detected from the file signature, not the extension.
func OpenFile(path string, opts ...Option) (*Document, error) {
	lim := limits(opts)
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > lim.MaxFileSize {
		return nil, fmt.Errorf("%w: file is %d bytes", ErrLimit, st.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Open(bytes.NewReader(data), int64(len(data)), opts...)
}

// Open parses a document from r. Images returned in the document read
// lazily from r, so r must stay valid while they are used.
func Open(r io.ReaderAt, size int64, opts ...Option) (doc *Document, err error) {
	lim := limits(opts)
	if size > lim.MaxFileSize {
		return nil, fmt.Errorf("%w: file is %d bytes", ErrLimit, size)
	}
	if recoverPanics {
		defer func() {
			if p := recover(); p != nil {
				doc, err = nil, fmt.Errorf("%w: internal error: %v", ErrMalformed, p)
			}
		}()
	}
	head := make([]byte, 32)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return openHWPX(r, size, lim)
	case bytes.HasPrefix(head, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}):
		return openHWP5(r, size, lim)
	case bytes.HasPrefix(head, []byte("HWP Document File")):
		return nil, fmt.Errorf("%w: HWP 3.x or older", ErrUnsupportedVersion)
	}
	return nil, ErrNotHWP
}

func limits(opts []Option) Limits {
	l := DefaultLimits
	for _, o := range opts {
		o(&l)
	}
	return l
}

// budget is an allowance of bytes read or inflated from one document,
// shared by all its streams. It is atomic because images may be opened
// from several goroutines.
type budget struct{ left atomic.Int64 }

func newBudget(n int64) *budget {
	b := &budget{}
	b.left.Store(n)
	return b
}

// take spends n bytes and reports ErrLimit once the allowance is gone.
func (b *budget) take(n int64) error {
	if b.left.Add(-n) < 0 {
		return ErrLimit
	}
	return nil
}

func (b *budget) reader(r io.Reader) io.Reader { return &budgetReader{r, b} }

type budgetReader struct {
	r io.Reader
	b *budget
}

func (br *budgetReader) Read(p []byte) (int, error) {
	n, err := br.r.Read(p)
	if berr := br.b.take(int64(n)); berr != nil {
		return n, berr
	}
	return n, err
}
