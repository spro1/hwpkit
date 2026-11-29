package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "doc.hwpx")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"mimetype":              "application/hwp+zip",
		"Contents/section0.xml": `<sec><p><run><t>안녕</t></run></p></sec>`,
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	os.WriteFile(file, buf.Bytes(), 0o644)

	out := filepath.Join(dir, "out.md")
	var stdout, stderr bytes.Buffer
	// flags after the file name must work too
	if code := run([]string{"md", file, "-o", out, "--tables", "gfm"}, &stdout, &stderr); code != 0 {
		t.Fatalf("md exit %d: %s", code, stderr.String())
	}
	if b, _ := os.ReadFile(out); string(b) != "안녕\n" {
		t.Errorf("md output %q", b)
	}
	for _, cmd := range []string{"json", "text", "info"} {
		stdout.Reset()
		if code := run([]string{cmd, file}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "안녕") && cmd != "info" {
			t.Errorf("%s exit %d: %q %s", cmd, code, stdout.String(), stderr.String())
		}
	}
	if code := run([]string{"md"}, &stdout, &stderr); code != 2 {
		t.Errorf("missing file: exit %d, want 2", code)
	}
	if code := run([]string{"md", filepath.Join(dir, "nope.hwpx")}, &stdout, &stderr); code != 1 {
		t.Errorf("unreadable file: exit %d, want 1", code)
	}
}
