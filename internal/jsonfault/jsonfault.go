// Package jsonfault는 JSON 해석 오류를 종류와 위치로만 적는다.
package jsonfault

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Describe는 err를 입력 값이 없는 오류로 바꾼다. 라이브러리의 문구는 모르는 필드의 이름, 숫자, 시각을 인용한다.
// 위치는 dec이 읽은 바이트 수다.
func Describe(dec *json.Decoder, err error) error {
	var syntax *json.SyntaxError
	var typed *json.UnmarshalTypeError
	at := dec.InputOffset()
	switch {
	case errors.Is(err, io.EOF):
		return errors.New("JSON 값이 없다")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New("JSON이 중간에 끝났다")
	case errors.As(err, &syntax):
		return fmt.Errorf("%d번째 바이트: JSON 문법이 맞지 않는다", syntax.Offset)
	case errors.As(err, &typed):
		return fmt.Errorf("%d번째 바이트 앞: 값의 형식이 맞지 않는다", at)
	}
	return fmt.Errorf("%d번째 바이트 앞: 모르는 필드나 읽을 수 없는 값이 있다", at)
}
