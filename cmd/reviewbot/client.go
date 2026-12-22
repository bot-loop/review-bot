package main

import (
	"errors"

	"github.com/bot-loop/review-bot/model"
)

var errUnknownProvider = errors.New("모르는 모델 제공자")

type clientFunc func(provider, key string) (model.Client, error)

// newClient는 제공자 이름으로 모델 클라이언트를 고른다. 연결한 제공자가 아직 없어 모든 이름이 실패한다.
func newClient(_, _ string) (model.Client, error) { return nil, errUnknownProvider }
