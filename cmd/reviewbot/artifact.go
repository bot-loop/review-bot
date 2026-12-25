package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// maxArtifactBytes는 내려받은 zip 파일의 크기 한도다.
const maxArtifactBytes = 2 << 20

// readArtifact는 skip-decompress로 받은 폴더의 zip 하나를 디스크에 풀지 않고 읽는다.
// 항목의 수와 이름이 want와 정확히 같아야 하고 항목 하나는 limit 바이트를 넘을 수 없다.
// digest는 zip 바이트의 SHA-256이다. 폴더가 없으면 오류가 fs.ErrNotExist를 감싼다.
// 오류 문구에는 zip 안의 이름을 넣지 않는다(PR 작성자나 모델이 정할 수 있는 글).
func readArtifact(dir string, want []string, limit int64) (files map[string][]byte, digest string, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	if len(entries) != 1 {
		return nil, "", errors.New("artifact 폴더의 항목이 하나가 아니다")
	}
	path := filepath.Join(dir, entries[0].Name())
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "", errors.New("artifact 파일을 확인할 수 없다")
	}
	if !info.Mode().IsRegular() {
		return nil, "", errors.New("artifact가 일반 파일이 아니다")
	}
	data, _, err := readLimited(path, maxArtifactBytes)
	if err != nil {
		return nil, "", errors.New("artifact를 읽을 수 없거나 크기 한도를 넘었다")
	}
	sum := sha256.Sum256(data)

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", errors.New("artifact가 zip 형식이 아니다")
	}
	if len(zr.File) != len(want) {
		return nil, "", errors.New("artifact의 항목 수가 다르다")
	}
	files = make(map[string][]byte, len(want))
	for _, f := range zr.File {
		if _, dup := files[f.Name]; dup || !slices.Contains(want, f.Name) || !f.Mode().IsRegular() {
			return nil, "", errors.New("artifact에 정해지지 않은 항목이 있다")
		}
		content, err := readZipEntry(f, limit)
		if err != nil {
			return nil, "", err
		}
		files[f.Name] = content
	}
	return files, hex.EncodeToString(sum[:]), nil
}

// readZipEntry는 limit+1 바이트까지만 푼다. zip 머리글의 크기는 믿지 않는다.
func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, errors.New("artifact 항목을 열 수 없다")
	}
	defer func() { _ = rc.Close() }() // 읽기 전용이라 닫기 실패는 결과에 영향이 없다
	content, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, errors.New("artifact 항목을 풀 수 없다")
	}
	if int64(len(content)) > limit {
		return nil, errors.New("artifact 항목이 크기 한도를 넘었다")
	}
	return content, nil
}

// decodeStrict는 모르는 필드와 뒤따르는 값을 거부하고 JSON 값 하나를 읽는다.
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSON 값 뒤에 내용이 더 있다")
	}
	return nil
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeDirAtomic은 같은 상위 폴더의 임시 폴더에 다 쓴 뒤 out으로 rename한다. out이 이미 있으면 실패한다.
func writeDirAtomic(out string, files map[string][]byte) (err error) {
	if _, err := os.Lstat(out); err == nil {
		return errors.New("--out: 출력 폴더가 이미 있다")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer func() {
		if err != nil {
			err = writeFailure(out, err)
		}
	}()
	tmp, err := os.MkdirTemp(filepath.Dir(out), ".reviewbot-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(tmp) // 이미 오류를 돌려주는 중이라 정리 실패는 덧붙이지 않는다
		}
	}()
	for name, data := range files {
		if err = os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	if err = os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	return os.Rename(tmp, out)
}
