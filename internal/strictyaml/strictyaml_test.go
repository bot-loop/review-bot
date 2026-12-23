package strictyaml

import (
	"errors"
	"testing"
)

func TestLoad(t *testing.T) {
	var doc struct {
		Version int `yaml:"version"`
	}
	if err := Load([]byte("version: 3\n"), &doc); err != nil || doc.Version != 3 {
		t.Errorf("doc = %+v, err = %v", doc, err)
	}
	const want = "1번째 줄: 값의 형식이 맞지 않는다; 2번째 줄: 모르는 키가 있다"
	if err := Load([]byte("version: \"\\eSECRET\"\n\"\\eSECRET\": 1\n"), &doc); err == nil || err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
}

// 라이브러리의 오류 형식이 바뀌어도 원문을 옮기지 않는다.
func TestLoadErrorOfUnknownType(t *testing.T) {
	if err := loadError(errors.New("\x1bSECRET")); err.Error() != "YAML을 해석할 수 없다" {
		t.Errorf("err = %q", err)
	}
}
