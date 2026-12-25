package jsonfault

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDescribe(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"빈 입력":   {"", "JSON 값이 없다"},
		"잘림":     {`{"n":`, "JSON이 중간에 끝났다"},
		"문법":     {`{"n":@}`, "6번째 바이트: JSON 문법이 맞지 않는다"},
		"형식":     {`{"n":"sk-fake-1"}`, "17번째 바이트 앞: 값의 형식이 맞지 않는다"},
		"큰 수":    {`{"n":98765432109876543210}`, "26번째 바이트 앞: 값의 형식이 맞지 않는다"},
		"모르는 필드": {`{"sk-fake-1\u001b":1}`, "21번째 바이트 앞: 모르는 필드나 읽을 수 없는 값이 있다"},
		"시각":     {`{"at":"sk-fake-1"}`, "18번째 바이트 앞: 모르는 필드나 읽을 수 없는 값이 있다"},
	} {
		t.Run(name, func(t *testing.T) {
			var v struct {
				N  int       `json:"n"`
				At time.Time `json:"at"`
			}
			dec := json.NewDecoder(strings.NewReader(c.in))
			dec.DisallowUnknownFields()
			err := dec.Decode(&v)
			if err == nil {
				t.Fatal("오류여야 한다")
			}
			if got := Describe(dec, err).Error(); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
