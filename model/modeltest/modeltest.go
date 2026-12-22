// Package modeltest는 테스트에서 쓰는 가짜 model.Client다. 테스트 밖에서 가져다 쓰지 않는다.
package modeltest

import (
	"context"
	"errors"
	"time"

	"github.com/bot-loop/review-bot/model"
)

// blockLimit은 ctx에 시간 제한이 없을 때 Block이 테스트를 멈춰 세우지 않게 하는 한도다.
const blockLimit = 5 * time.Second

// Reply는 호출 하나에 돌려줄 값이다. Block이면 ctx가 끝날 때까지 기다린다.
type Reply struct {
	Response model.Response
	Err      error
	Block    bool
}

// Client는 Replies를 순서대로 돌려주고 받은 요청을 남긴다.
type Client struct {
	Replies  []Reply
	Requests []model.Request // 길이가 호출 횟수다
}

// Generate는 model.Client를 구현한다.
func (c *Client) Generate(ctx context.Context, req model.Request) (model.Response, error) {
	c.Requests = append(c.Requests, req)
	if len(c.Requests) > len(c.Replies) {
		return model.Response{}, errors.New("modeltest: 정한 응답보다 많이 불렀다")
	}
	r := c.Replies[len(c.Requests)-1]
	if r.Block {
		select {
		case <-ctx.Done():
			return model.Response{}, ctx.Err()
		case <-time.After(blockLimit):
			return model.Response{}, errors.New("modeltest: ctx에 시간 제한이 없다")
		}
	}
	return r.Response, r.Err
}
