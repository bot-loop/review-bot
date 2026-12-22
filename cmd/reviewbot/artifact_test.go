package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zipEntry struct {
	name, body string
	mode       os.FileMode
}

func zipBytes(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// artifactDir은 download-artifact가 skip-decompress로 남기는 폴더(zip 하나)를 만든다.
func artifactDir(t *testing.T, data []byte) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "artifact")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "any-name.zip", string(data))
	return dir
}

func TestReadArtifact(t *testing.T) {
	data := zipBytes(t, zipEntry{name: "a", body: "1"}, zipEntry{name: "b", body: "22"})
	files, digest, err := readArtifact(artifactDir(t, data), []string{"a", "b"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if string(files["a"]) != "1" || string(files["b"]) != "22" || digest != hex.EncodeToString(sum[:]) {
		t.Errorf("files=%q digest=%s", files, digest)
	}
}

func TestReadArtifactRejectsUnexpectedEntries(t *testing.T) {
	a, b := zipEntry{name: "a"}, zipEntry{name: "b"}
	cases := map[string][]zipEntry{
		"extra":     {a, b, {name: "c"}},
		"missing":   {a},
		"renamed":   {a, {name: "c"}},
		"duplicate": {a, a},
		"parent":    {a, {name: "../b"}},
		"absolute":  {a, {name: "/b"}},
		"folder":    {a, {name: "b/"}},
		"symlink":   {a, {name: "b", body: "/etc/passwd", mode: os.ModeSymlink | 0o777}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := readArtifact(artifactDir(t, zipBytes(t, entries...)), []string{"a", "b"}, 100); err == nil {
				t.Error("거부해야 한다")
			}
		})
	}
}

func TestReadArtifactRejectsBadDirectory(t *testing.T) {
	want := []string{"a"}
	ok := zipBytes(t, zipEntry{name: "a"})

	if _, _, err := readArtifact(filepath.Join(t.TempDir(), "none"), want, 1); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("없는 폴더: %v", err)
	}
	two := artifactDir(t, ok)
	writeFile(t, two, "second.zip", string(ok))
	link := t.TempDir()
	if err := os.Symlink(filepath.Join(artifactDir(t, ok), "any-name.zip"), filepath.Join(link, "a.zip")); err != nil {
		t.Fatal(err)
	}
	big := artifactDir(t, append(ok, make([]byte, maxArtifactBytes)...))
	for name, dir := range map[string]string{
		"empty": t.TempDir(), "two": two, "symlink": link, "too_big": big,
		"not_zip": artifactDir(t, []byte("plain")),
	} {
		if _, _, err := readArtifact(dir, want, 1); err == nil {
			t.Errorf("%s: 거부해야 한다", name)
		}
	}
}

func TestReadArtifactLimitsExpandedSize(t *testing.T) {
	data := zipBytes(t, zipEntry{name: "a", body: strings.Repeat("0", 1001)})
	if len(data) > 1000 {
		t.Fatalf("압축본이 %d바이트라 압축 폭탄 사례가 아니다", len(data))
	}
	if _, _, err := readArtifact(artifactDir(t, data), []string{"a"}, 1000); err == nil {
		t.Error("푼 크기가 한도를 넘으면 거부해야 한다")
	}
	if _, _, err := readArtifact(artifactDir(t, data), []string{"a"}, 1001); err != nil {
		t.Errorf("한도와 같은 크기: %v", err)
	}
}
