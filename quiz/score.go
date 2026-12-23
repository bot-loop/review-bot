package quiz

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 퀴즈 댓글을 다는 계정. 게시 계정이 바뀌면 함께 바꾼다.
const (
	botLogin = "github-actions[bot]"
	botType  = "Bot"
)

// Score 이름은 bot-record의 것이다.
const (
	scoreAttempted = "quiz_attempted"
	scoreCorrect   = "quiz_correct"
)

// Score.Undecidable 값.
const (
	ReasonNoAnswer      = "no_answer"
	ReasonAmbiguous     = "ambiguous"
	ReasonOutOfRange    = "out_of_range"
	ReasonEdited        = "edited"
	ReasonPROpen        = "pr_open"
	ReasonNoQuizComment = "no_quiz_comment"
)

var (
	markerRe = regexp.MustCompile(`^<!-- reviewbot:quiz v=1 head=([0-9a-f]{40}|[0-9a-f]{64}) -->$`)
	answerRe = regexp.MustCompile(`^/quiz( +[1-5][A-Da-d])+$`)
)

// Comment는 PR의 이슈 댓글 하나다.
type Comment struct {
	ID                   int64
	Login, Type, Body    string
	CreatedAt, UpdatedAt time.Time
}

// Result는 채점 결과다. Repository와 PRNumber는 호출자가 채운다.
type Result struct {
	Version       int     `json:"version"`
	Repository    string  `json:"repository"`
	PRNumber      int     `json:"pr_number"`
	HeadSHA       string  `json:"head_sha"`
	AnswerComment *int64  `json:"answer_comment"`
	Scores        []Entry `json:"scores"`
}

// Entry는 Score 하나다. Value가 null이면 판정 불가이고 Undecidable에 이유가 있다.
type Entry struct {
	Name        string `json:"name"`
	Question    int    `json:"question,omitempty"`
	Value       *bool  `json:"value"`
	Undecidable string `json:"undecidable,omitempty"`
}

// Score는 PR 작성자의 첫 답을 채점한다. comments는 작성 순서다.
// 고친 댓글의 원래 글은 알 수 없다. 작성자가 첫 답이나 그 앞의 댓글을 고쳤으면 그 답은 판정 불가다.
func Score(q Quiz, author string, closed bool, comments []Comment) Result {
	res := Result{Version: Version, HeadSHA: q.HeadSHA}
	start := slices.IndexFunc(comments, func(c Comment) bool {
		return fromBot(c) && firstLine(c.Body) == marker(q.HeadSHA)
	})
	if start < 0 {
		res.Scores = []Entry{undecided(scoreAttempted, 0, ReasonNoQuizComment)}
		return res
	}
	edited := false
	for _, c := range comments[start+1:] {
		line := firstLine(c.Body)
		// 다음 퀴즈 뒤의 답은 그 퀴즈의 것이다.
		if fromBot(c) && markerRe.MatchString(line) {
			break
		}
		if c.Login != author {
			continue
		}
		edited = edited || !c.UpdatedAt.Equal(c.CreatedAt)
		if !answerRe.MatchString(line) {
			continue
		}
		res.AnswerComment = &c.ID
		res.Scores = append([]Entry{decided(scoreAttempted, 0, true)},
			grade(q.Questions, line, edited)...)
		return res
	}
	switch {
	case !closed:
		res.Scores = []Entry{undecided(scoreAttempted, 0, ReasonPROpen)}
	case edited:
		res.Scores = []Entry{undecided(scoreAttempted, 0, ReasonEdited)}
	default:
		res.Scores = []Entry{decided(scoreAttempted, 0, false)}
	}
	return res
}

// grade는 answerRe에 맞는 답 줄을 문항별로 채점한다. 없는 문항 번호의 답도 out_of_range로 남긴다.
func grade(questions []Question, line string, edited bool) []Entry {
	answers := map[int][]int{}
	for _, token := range strings.Fields(line)[1:] {
		n, _ := strconv.Atoi(token[:1]) // answerRe가 숫자 한 자리와 글자 하나만 통과시킨다
		answers[n] = append(answers[n], int(strings.ToUpper(token[1:])[0]-'A')+1)
	}
	var out []Entry
	for i, q := range questions {
		n := i + 1
		got := answers[n]
		delete(answers, n)
		switch {
		case edited:
			out = append(out, undecided(scoreCorrect, n, ReasonEdited))
		case len(got) == 0:
			out = append(out, undecided(scoreCorrect, n, ReasonNoAnswer))
		case len(got) > 1:
			out = append(out, undecided(scoreCorrect, n, ReasonAmbiguous))
		case got[0] > len(q.Choices):
			out = append(out, undecided(scoreCorrect, n, ReasonOutOfRange))
		default:
			out = append(out, decided(scoreCorrect, n, got[0] == q.Answer))
		}
	}
	if !edited {
		for _, n := range slices.Sorted(maps.Keys(answers)) {
			out = append(out, undecided(scoreCorrect, n, ReasonOutOfRange))
		}
	}
	return out
}

func fromBot(c Comment) bool { return c.Login == botLogin && c.Type == botType }

// firstLine은 본문 첫 줄에서 앞뒤 공백과 CR을 뗀 것이다.
func firstLine(body string) string {
	line, _, _ := strings.Cut(body, "\n")
	return strings.TrimSpace(line)
}

func decided(name string, question int, v bool) Entry {
	return Entry{Name: name, Question: question, Value: &v}
}

func undecided(name string, question int, reason string) Entry {
	return Entry{Name: name, Question: question, Undecidable: reason}
}
