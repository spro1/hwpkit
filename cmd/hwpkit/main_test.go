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

func TestUsageErrorKeepsOutput(t *testing.T) {
	dir := t.TempDir()
	file := writeDoc(t, dir, false)
	out := filepath.Join(dir, "keep.md")
	os.WriteFile(out, []byte("precious"), 0o644)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"md", file, "-o", out, "--tables", "bogus"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if b, _ := os.ReadFile(out); string(b) != "precious" {
		t.Errorf("output truncated by a usage error: %q", b)
	}
}

func TestFailedRenderKeepsOutput(t *testing.T) {
	dir := t.TempDir()
	file := writeDoc(t, dir, true)
	out := filepath.Join(dir, "keep.md")
	os.WriteFile(out, []byte("precious"), 0o644)
	notDir := filepath.Join(dir, "file")
	os.WriteFile(notDir, nil, 0o644)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"md", file, "-o", out, "--assets", notDir}, &stdout, &stderr); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if b, _ := os.ReadFile(out); string(b) != "precious" {
		t.Errorf("output replaced by a failed render: %q", b)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".hwpkit-*")); len(m) > 0 {
		t.Errorf("temp file left behind: %v", m)
	}
}

func TestOutputKeepsModeAndDevices(t *testing.T) {
	dir := t.TempDir()
	file := writeDoc(t, dir, false)
	out := filepath.Join(dir, "priv.md")
	os.WriteFile(out, []byte("old"), 0o600)
	var stdout, stderr bytes.Buffer
	for _, o := range []string{out, os.DevNull} {
		if code := run([]string{"text", file, "-o", o}, &stdout, &stderr); code != 0 {
			t.Errorf("-o %s: exit %d: %s", o, code, stderr.String())
		}
	}
	if fi, _ := os.Stat(out); fi.Mode().Perm() != 0o600 || fi.Size() == 3 {
		t.Errorf("mode %v size %d, want 0600 and new content", fi.Mode().Perm(), fi.Size())
	}
	// a read-only directory: no temporary file can be made, the file itself is still writable
	ro := filepath.Join(dir, "ro")
	os.Mkdir(ro, 0o755)
	os.WriteFile(filepath.Join(ro, "a.md"), []byte("old"), 0o644)
	os.Chmod(ro, 0o555)
	defer os.Chmod(ro, 0o755)
	if code := run([]string{"text", file, "-o", filepath.Join(ro, "a.md")}, &stdout, &stderr); code != 0 && os.Getuid() != 0 {
		t.Errorf("read-only directory: exit %d: %s", code, stderr.String())
	}
	// a failed render of a new file leaves nothing behind
	notDir := filepath.Join(dir, "plain")
	os.WriteFile(notDir, nil, 0o644)
	img, fresh := writeDoc(t, t.TempDir(), true), filepath.Join(dir, "fresh.md")
	if code := run([]string{"md", img, "-o", fresh, "--assets", notDir}, &stdout, &stderr); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Error("half-written new file left behind")
	}
}

func TestAssetLinksRelativeToOutput(t *testing.T) {
	dir := t.TempDir()
	file := writeDoc(t, dir, true)
	out := filepath.Join(dir, "out", "doc.md")
	os.MkdirAll(filepath.Dir(out), 0o755)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"md", file, "-o", out, "--assets", filepath.Join(dir, "out", "img")}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "](img/a.png)") {
		t.Errorf("link not relative to the Markdown file: %q", b)
	}
}

// writeDoc writes a small HWPX, optionally holding one picture.
func writeDoc(t *testing.T, dir string, withImage bool) string {
	files := map[string]string{"mimetype": "application/hwp+zip", "Contents/section0.xml": `<sec><p><run><t>안녕</t></run></p></sec>`}
	if withImage {
		files["BinData/a.png"] = "png"
		files["Contents/content.hpf"] = `<package><manifest><item id="a" href="BinData/a.png" media-type="image/png"/></manifest></package>`
		files["Contents/section0.xml"] = `<sec><p><run><pic><img binaryItemIDRef="a"/></pic></run></p></sec>`
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	p := filepath.Join(dir, "doc.hwpx")
	os.WriteFile(p, buf.Bytes(), 0o644)
	return p
}
