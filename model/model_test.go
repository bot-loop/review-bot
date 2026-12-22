package model

import "testing"

func TestPromptVersion(t *testing.T) {
	// printf 'abc' | shasum -a 256 의 앞 12자
	if got := PromptVersion([]byte("abc")); got != "ba7816bf8f01" {
		t.Errorf("PromptVersion = %q", got)
	}
}
