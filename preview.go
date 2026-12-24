package hwpkit

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// maxPreview bounds the preview text; Hangul writes only the first part of the document.
const maxPreview = 1 << 20

// Preview returns the preview text Hangul stores in the file (PrvText).
// It is fast but covers only the start of the document and has no structure.
// Of the limits only MaxFileSize and MaxDecompressed apply.
func Preview(r io.ReaderAt, size int64, opts ...Option) (text string, err error) {
	lim := limits(opts)
	if size > lim.MaxFileSize {
		return "", fmt.Errorf("%w: file is %d bytes", ErrLimit, size)
	}
	if recoverPanics {
		defer func() {
			if p := recover(); p != nil {
				text, err = "", fmt.Errorf("%w: internal error: %v", ErrMalformed, p)
			}
		}()
	}
	head := make([]byte, 8)
	n, _ := r.ReadAt(head, 0)
	switch {
	case bytes.HasPrefix(head[:n], []byte("PK\x03\x04")):
		zr, err := zip.NewReader(r, size)
		if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
			return "", fmt.Errorf("%w: zip: %v", ErrMalformed, err)
		}
		f, err := zr.Open("Preview/PrvText.txt")
		if err != nil {
			return "", fmt.Errorf("%w: no preview text", ErrMalformed)
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxPreview))
		return strings.ReplaceAll(string(b), "\r\n", "\n"), err
	case bytes.HasPrefix(head[:n], []byte{0xD0, 0xCF, 0x11, 0xE0}):
		// The directory and the mini stream belong to the whole file, not to the preview.
		c, err := openCFB(r, size, newBudget(lim.MaxDecompressed))
		if err != nil {
			return "", err
		}
		b, err := c.read("PrvText", newBudget(maxPreview))
		if err != nil {
			return "", err
		}
		return strings.ReplaceAll(u16(b), "\r\n", "\n"), nil
	}
	return "", ErrNotHWP
}
