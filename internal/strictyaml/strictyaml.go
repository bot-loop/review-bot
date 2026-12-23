// Package strictyaml은 사람이 쓰는 YAML 파일을 모르는 키 없이 읽는다.
package strictyaml

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Load는 문서 하나를 v에 읽는다. 모르는 키는 오류다.
// 오류는 줄 번호와 종류만 적은 한 줄이다. PR 작성자가 쓴 키와 값이 CI 로그에 나오지 않게 한다.
func Load(data []byte, v any) error {
	if err := yaml.Load(data, v, yaml.WithKnownFields()); err != nil {
		return loadError(err)
	}
	return nil
}

// loadError는 YAML 해석 오류를 줄 번호와 종류로만 바꾼다. 라이브러리의 문구에는 입력의 키와 값이 섞인다.
func loadError(err error) error {
	var many *yaml.LoadErrors
	var one *yaml.LoadError
	var list []*yaml.LoadError
	switch {
	case errors.As(err, &many):
		list = many.Errors
	case errors.As(err, &one):
		list = []*yaml.LoadError{one}
	default:
		return errors.New("YAML을 해석할 수 없다")
	}
	msgs := make([]string, len(list))
	for i, e := range list {
		msgs[i] = loadErrorKind(e)
		// 라이브러리가 줄을 모르면 0이다.
		if e.Mark.Line > 0 {
			msgs[i] = fmt.Sprintf("%d번째 줄: %s", e.Mark.Line, msgs[i])
		}
	}
	return errors.New(strings.Join(msgs, "; "))
}

// loadErrorKind는 해석 오류의 종류다. resolver와 constructor 단계는 종류를 나눈 필드가 없어 라이브러리가 붙인 앞머리로 고른다.
func loadErrorKind(e *yaml.LoadError) string {
	switch e.Stage {
	case yaml.ReaderStage:
		return "쓸 수 없는 문자가 있다"
	case yaml.ScannerStage, yaml.ParserStage:
		return "YAML 문법이 맞지 않는다"
	case yaml.ComposerStage:
		return "앵커나 별칭이 잘못됐다"
	}
	for _, k := range []struct{ prefix, kind string }{
		{"field ", "모르는 키가 있다"},
		{"mapping key ", "같은 키가 둘이다"},
		{"cannot construct ", "값의 형식이 맞지 않는다"},
		{"yaml: no documents", "문서가 없다"},
		{"yaml: expected single document", "문서가 둘 이상이다"},
	} {
		if strings.HasPrefix(e.Message, k.prefix) {
			return k.kind
		}
	}
	return "YAML을 해석할 수 없다"
}
