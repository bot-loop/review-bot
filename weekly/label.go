package weekly

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/bot-loop/bot-record/record"
	"go.yaml.in/yaml/v4"

	"github.com/bot-loop/review-bot/finding"
	"github.com/bot-loop/review-bot/policy"
)

// LabelVersion은 라벨 파일의 version 값이다.
const LabelVersion = 1

// GitHub 계정 이름. 대괄호가 없어 "이름[bot]" 꼴의 봇 계정은 통과하지 못한다.
var accountRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)

// LabelFile은 labels/<주>.yaml이다. Labels는 표본 목록이고 라벨 전인 항목도 담는다.
type LabelFile struct {
	Version int
	Week    Week
	Sample  policy.Sample
	Labels  []Label
}

// Label은 지적이나 놓침 후보 하나의 라벨이다.
type Label struct {
	Repository string
	PRNumber   int
	FindingID  string
	Label      record.FindingLabel // 빈 값이면 라벨 전
	Severity   finding.Severity    // missed일 때만
	By         string
}

type labelDoc struct {
	Version *int              `yaml:"version"`
	Week    string            `yaml:"week"`
	Sample  *policy.SampleDoc `yaml:"sample"`
	Labels  []*labelEntry     `yaml:"labels"`
}

type labelEntry struct {
	PR       string  `yaml:"pr"`
	Finding  string  `yaml:"finding"`
	Label    *string `yaml:"label"`
	Severity string  `yaml:"severity"`
	By       string  `yaml:"by"`
}

// target은 기록에 있는 라벨 대상이다.
type target struct {
	repository string
	number     int
	candidate  bool
}

// DecodeLabels는 주 w의 라벨 파일을 읽고 그 주의 기록 rec과 대조한다.
// 라벨 파일은 PR 작성자가 쓰는 글이라 오류 문구에 키와 값을 옮기지 않는다.
func DecodeLabels(data []byte, w Week, rec Record) (LabelFile, error) {
	var doc labelDoc
	if err := yaml.Load(data, &doc, yaml.WithKnownFields()); err != nil {
		return LabelFile{}, loadError(err)
	}
	if doc.Version == nil || *doc.Version != LabelVersion {
		return LabelFile{}, fmt.Errorf("version은 %d이어야 한다", LabelVersion)
	}
	if doc.Week != w.String() {
		return LabelFile{}, fmt.Errorf("week가 %s가 아니다", w)
	}
	sample, err := doc.Sample.Sample()
	if err != nil {
		return LabelFile{}, err
	}
	if doc.Labels == nil {
		return LabelFile{}, errors.New("labels가 있어야 한다")
	}

	prs, targets := targetsOf(rec)
	out := LabelFile{Version: LabelVersion, Week: w, Sample: sample, Labels: []Label{}}
	seen := map[[2]string]bool{}
	for i, e := range doc.Labels {
		fail := func(msg string) (LabelFile, error) {
			return LabelFile{}, fmt.Errorf("labels[%d]: %s", i, msg)
		}
		if e == nil {
			return fail("빈 항목이다")
		}
		if !prs[e.PR] {
			return fail("기록에 없는 PR이다")
		}
		key := [2]string{e.PR, e.Finding}
		t, ok := targets[key]
		if !ok {
			return fail("기록에 없는 지적 id다")
		}
		if seen[key] {
			return fail("같은 지적의 라벨이 둘이다")
		}
		seen[key] = true

		l := Label{Repository: t.repository, PRNumber: t.number, FindingID: e.Finding,
			Severity: finding.Severity(e.Severity), By: e.By}
		if e.Label == nil {
			if e.By != "" {
				return fail("label이 null인데 by가 있다")
			}
		} else {
			l.Label = record.FindingLabel(*e.Label)
			switch {
			case !l.Label.Valid():
				return fail("정해진 여섯 라벨이 아니다")
			case t.candidate && l.Label != record.Missed && l.Label != record.FalsePositive:
				return fail("놓침 후보에는 missed, false_positive만 쓴다")
			case !t.candidate && l.Label == record.Missed:
				return fail("지적에는 missed를 쓰지 않는다")
			case e.By == "":
				return fail("by가 없다")
			case !accountRe.MatchString(e.By):
				return fail("by가 사람의 GitHub 계정 이름이 아니다")
			}
		}
		if l.Label == record.Missed {
			if l.Severity.Rank() == 0 {
				return fail("missed에는 severity(critical, high, medium, low)가 있어야 한다")
			}
		} else if e.Severity != "" {
			return fail("severity는 missed에만 적는다")
		}
		out.Labels = append(out.Labels, l)
	}
	return out, nil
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

// targetsOf는 기록의 PR과, (PR, id)로 찾는 라벨 대상이다.
func targetsOf(rec Record) (prs map[string]bool, targets map[[2]string]target) {
	prs, targets = map[string]bool{}, map[[2]string]target{}
	for _, pr := range rec.PRs {
		key := prKey(pr.Repository, pr.PRNumber)
		prs[key] = true
		for _, f := range pr.Findings {
			targets[[2]string{key, f.ID}] = target{repository: pr.Repository, number: pr.PRNumber}
		}
		if pr.Followup == nil {
			continue
		}
		for _, c := range pr.Followup.Candidates {
			targets[[2]string{key, c.ID}] = target{repository: pr.Repository, number: pr.PRNumber, candidate: true}
		}
	}
	return prs, targets
}
