package quiz

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const testAuthor = "dev"

var testTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func comment(id int64, login, body string) Comment {
	kind := "User"
	if login == botLogin {
		kind = botType
	}
	return Comment{ID: id, Login: login, Type: kind, Body: body, CreatedAt: testTime, UpdatedAt: testTime}
}

func quizComment(id int64, head string) Comment {
	return comment(id, botLogin, marker(head)+"\n## 이해 확인 문제\n")
}

// scoreQuizOf는 정답이 1C, 2B인 두 문항을 채점한다.
func scoreQuizOf(closed bool, comments ...Comment) Result {
	first, second := good(), good()
	second.Answer = 2
	return Score(testQuiz(first, second), testAuthor, closed, comments)
}

// scores는 채점을 "이름[문항]=값(이유)" 한 줄로 만든다.
func scores(t *testing.T, r Result) string {
	t.Helper()
	var out []string
	for _, e := range r.Scores {
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(data))
	}
	s := strings.Join(out, " ")
	s = strings.NewReplacer(`{"name":"quiz_`, "", `"`, "", "}", "").Replace(s)
	return strings.NewReplacer(",question:", "#", ",value:", "=", ",undecidable:", "/").Replace(s)
}

func TestQuizScore(t *testing.T) {
	answer := func(body string) []Comment {
		return []Comment{quizComment(1, testHead), comment(2, testAuthor, body)}
	}
	edited := answer("/quiz 1C 2B 3A")
	edited[1].UpdatedAt = testTime.Add(time.Second)
	cases := map[string]struct {
		closed   bool
		comments []Comment
		want     string
	}{
		"correct":               {false, answer("/quiz 1C 2B"), "attempted=true correct#1=true correct#2=true"},
		"wrong":                 {false, answer("/quiz 1A 2C"), "attempted=true correct#1=false correct#2=false"},
		"lower_crlf":            {false, answer("  /quiz 2b  1c \r\n덧붙임"), "attempted=true correct#1=true correct#2=true"},
		"missing":               {false, answer("/quiz 1C"), "attempted=true correct#1=true correct#2=null/no_answer"},
		"ambiguous":             {false, answer("/quiz 1C 1C 2B"), "attempted=true correct#1=null/ambiguous correct#2=true"},
		"no_such_choice":        {false, answer("/quiz 1D 2B"), "attempted=true correct#1=null/out_of_range correct#2=true"},
		"no_such_question":      {false, answer("/quiz 5A 3A 1C 2B"), "attempted=true correct#1=true correct#2=true correct#3=null/out_of_range correct#5=null/out_of_range"},
		"edited":                {false, edited, "attempted=true correct#1=null/edited correct#2=null/edited"},
		"open_without_answer":   {false, answer("LGTM"), "attempted=null/pr_open"},
		"closed_without_answer": {true, answer("답은 /quiz 1C"), "attempted=false"},
		"answer_before_quiz":    {true, []Comment{comment(1, testAuthor, "/quiz 1C"), quizComment(2, testHead)}, "attempted=false"},
		"no_quiz_comment":       {true, []Comment{comment(2, testAuthor, "/quiz 1C")}, "attempted=null/no_quiz_comment"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := scoreQuizOf(c.closed, c.comments...)
			if s := scores(t, got); s != c.want {
				t.Errorf("scores = %s, want %s", s, c.want)
			}
			if answered := strings.HasPrefix(c.want, "attempted=true"); answered != (got.AnswerComment != nil) {
				t.Errorf("answer_comment = %v", got.AnswerComment)
			}
			if got.Version != 1 || got.HeadSHA != testHead {
				t.Errorf("result = %+v", got)
			}
		})
	}
}

func TestQuizScoreIgnoresOthers(t *testing.T) {
	got := scoreQuizOf(false, quizComment(1, testHead), comment(2, "other", "/quiz 1A 2A"), comment(3, testAuthor, "/quiz 1C 2B"))
	if got.AnswerComment == nil || *got.AnswerComment != 3 {
		t.Errorf("answer_comment = %v, scores = %s", got.AnswerComment, scores(t, got))
	}
}

func TestQuizScoreUsesFirstAnswer(t *testing.T) {
	got := scoreQuizOf(false, quizComment(1, testHead), comment(2, testAuthor, "/quiz 1A 2A"), comment(3, testAuthor, "/quiz 1C 2B"))
	if want := "attempted=true correct#1=false correct#2=false"; scores(t, got) != want || *got.AnswerComment != 2 {
		t.Errorf("answer_comment = %v, scores = %s", *got.AnswerComment, scores(t, got))
	}
}

func TestQuizScoreUsesMatchingQuiz(t *testing.T) {
	other := strings.Repeat("b", 40)
	// 다른 head의 퀴즈에 단 답은 세지 않는다.
	got := scoreQuizOf(false, quizComment(1, other), comment(2, testAuthor, "/quiz 1A"), quizComment(3, testHead),
		comment(4, testAuthor, "/quiz 1C 2B"))
	if got.AnswerComment == nil || *got.AnswerComment != 4 {
		t.Errorf("이전 퀴즈: %s", scores(t, got))
	}
	// 다음 퀴즈 뒤의 답은 그 퀴즈의 것이다.
	got = scoreQuizOf(true, quizComment(1, testHead), quizComment(2, other), comment(3, testAuthor, "/quiz 1C 2B"))
	if s := scores(t, got); s != "attempted=false" {
		t.Errorf("다음 퀴즈: %s", s)
	}
}

func TestQuizScoreIgnoresForgedMarker(t *testing.T) {
	forged := comment(1, "other", marker(testHead))
	got := scoreQuizOf(true, forged, comment(2, testAuthor, "/quiz 1C"))
	if s := scores(t, got); s != "attempted=null/no_quiz_comment" {
		t.Errorf("가짜 퀴즈: %s", s)
	}
	// 이름만 같은 사람 계정도 봇이 아니다.
	forged.Login, forged.Type = botLogin, "User"
	got = scoreQuizOf(true, forged, comment(2, testAuthor, "/quiz 1C"))
	if s := scores(t, got); s != "attempted=null/no_quiz_comment" {
		t.Errorf("사람 계정: %s", s)
	}
	// 남의 표식으로 답하는 구간을 끊을 수 없다.
	got = scoreQuizOf(false, quizComment(1, testHead), comment(2, "other", marker(testHead)), comment(3, testAuthor, "/quiz 1C 2B"))
	if got.AnswerComment == nil {
		t.Errorf("구간 끊기: %s", scores(t, got))
	}
}

// 고친 댓글의 원래 글은 알 수 없다. 첫 답이었을 수 있어 그 뒤의 답을 채점하지 않는다.
func TestQuizScoreAfterEditedComment(t *testing.T) {
	edit := func(c Comment) Comment {
		c.UpdatedAt = testTime.Add(time.Second)
		return c
	}
	start := quizComment(1, testHead)
	erased := edit(comment(2, testAuthor, "LGTM"))
	retry := comment(3, testAuthor, "/quiz 1C 2B")
	const graded, notGraded = "attempted=true correct#1=true correct#2=true", "attempted=true correct#1=null/edited correct#2=null/edited"
	cases := map[string]struct {
		closed   bool
		comments []Comment
		want     string
		answer   int64 // 0이면 답 댓글 없음
	}{
		"retry":                  {false, []Comment{start, erased, retry}, notGraded, 3},
		"retry_closed":           {true, []Comment{start, erased, retry}, notGraded, 3},
		"retry_after_plain":      {false, []Comment{start, erased, comment(4, testAuthor, "확인함"), retry}, notGraded, 3},
		"no_retry_closed":        {true, []Comment{start, erased}, "attempted=null/edited", 0},
		"no_retry_open":          {false, []Comment{start, erased}, "attempted=null/pr_open", 0},
		"unedited_comment":       {false, []Comment{start, comment(2, testAuthor, "LGTM"), retry}, graded, 3},
		"other_author":           {false, []Comment{start, edit(comment(2, "other", "LGTM")), retry}, graded, 3},
		"edited_before_quiz":     {false, []Comment{erased, start, retry}, graded, 3},
		"edited_after_answer":    {false, []Comment{start, retry, erased}, graded, 3},
		"edited_after_next_quiz": {true, []Comment{start, quizComment(4, strings.Repeat("b", 40)), erased}, "attempted=false", 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := scoreQuizOf(c.closed, c.comments...)
			var answer int64
			if got.AnswerComment != nil {
				answer = *got.AnswerComment
			}
			if s := scores(t, got); s != c.want || answer != c.answer {
				t.Errorf("answer_comment = %d, scores = %s, want %d, %s", answer, s, c.answer, c.want)
			}
		})
	}
}
