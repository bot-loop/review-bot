package finding

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 검사 한도.
const (
	maxPathBytes        = 512
	maxLineSpan         = 200
	maxEvidence         = 20
	maxBodyBytes        = 4000
	maxCounterexample   = 2000
	maxAccepted         = 100
	maxRejectedPathByte = 200
)

var categoryRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// Validate는 지적을 하나씩 검사한다. 걸린 이유를 모두 모아 하나라도 있으면 버린다.
// 오류를 돌려주지 않는 순수 함수다. 입력 오류는 DecodeFile·ParseDiff 단계에서 걸러진다.
func Validate(d Diff, f File) Result {
	res := Result{Version: ResultVersion, Accepted: []Finding{}, Rejected: []Rejected{}}
	seen := map[string]bool{}
	for idx, raw := range f.Findings {
		in, err := decodeInput(raw)
		if err != nil {
			res.Rejected = append(res.Rejected, Rejected{Index: idx, Reasons: []Reason{ReasonBadJSON}})
			continue
		}
		fd, reasons := check(d, in)
		rej := Rejected{Index: idx, Path: truncate(in.Path, maxRejectedPathByte), Reasons: reasons}
		if in.StartLine != nil {
			rej.StartLine = *in.StartLine
		}
		if in.EndLine != nil {
			rej.EndLine = *in.EndLine
		}
		if len(reasons) == 0 {
			if seen[fd.ID] {
				rej.Reasons = append(rej.Reasons, ReasonDuplicateID)
			}
			if len(res.Accepted) >= maxAccepted {
				rej.Reasons = append(rej.Reasons, ReasonTooMany)
			}
		}
		if len(rej.Reasons) > 0 {
			res.Rejected = append(res.Rejected, rej)
			continue
		}
		seen[fd.ID] = true
		res.Accepted = append(res.Accepted, fd)
	}
	return res
}

// check는 중복·개수 한도를 뺀 검사 1~15를 표 순서대로 돌린다.
func check(d Diff, in Input) (Finding, []Reason) {
	var reasons []Reason
	add := func(r Reason) { reasons = append(reasons, r) }

	hasLines := in.StartLine != nil && in.EndLine != nil
	if in.Path == "" || in.StartLine == nil || in.EndLine == nil || in.Severity == "" ||
		in.Category == "" || in.Confidence == nil || in.Body == "" {
		add(ReasonMissingField)
	}

	pathOK := in.Path != ""
	if pathOK && !validPath(in.Path) {
		add(ReasonBadPath)
		pathOK = false
	}

	linesOK := hasLines
	if hasLines && (*in.StartLine < 1 || *in.EndLine < *in.StartLine || *in.EndLine-*in.StartLine+1 > maxLineSpan) {
		add(ReasonBadLineRange)
		linesOK = false
	}

	if in.Severity != "" && Severity(in.Severity).Rank() == 0 {
		add(ReasonUnknownSev)
	}
	if in.Category != "" && !categoryRe.MatchString(in.Category) {
		add(ReasonBadCategory)
	}
	// !(0 <= c <= 1) 꼴이라 NaN도 걸린다.
	if in.Confidence != nil && !(*in.Confidence >= 0 && *in.Confidence <= 1) {
		add(ReasonBadConfidence)
	}

	evidence := normalizeEvidence(in.EvidenceLines)
	if len(in.EvidenceLines) == 0 {
		add(ReasonEmptyEvidence)
	} else if evidence[0] < 1 || len(evidence) > maxEvidence {
		add(ReasonBadEvidence)
	}

	if pathOK && linesOK {
		reasons = append(reasons, checkPosition(d, in.Path, *in.StartLine, *in.EndLine)...)
	}

	body, bodyChanged := Sanitize(in.Body)
	counter, counterChanged := Sanitize(in.Counterexample)
	if len(body) > maxBodyBytes || len(counter) > maxCounterexample {
		add(ReasonBodyTooLong)
	}
	if in.Body != "" && strings.TrimSpace(body) == "" {
		add(ReasonEmptyBody)
	}
	if len(reasons) > 0 {
		return Finding{}, reasons
	}

	fd := Finding{
		ID:             ID(in.Path, *in.StartLine, *in.EndLine, body),
		Path:           in.Path,
		StartLine:      *in.StartLine,
		EndLine:        *in.EndLine,
		Severity:       Severity(in.Severity),
		SeverityRaw:    Severity(in.Severity),
		Category:       in.Category,
		Confidence:     *in.Confidence,
		Body:           body,
		EvidenceLines:  evidence,
		Counterexample: counter,
		Sanitized:      mergeChanged(bodyChanged, counterChanged),
	}
	return fd, nil
}

// checkPosition은 검사 10~13이다. 경로와 줄 범위가 멀쩡할 때만 부른다.
func checkPosition(d Diff, path string, start, end int) []Reason {
	file, ok := d[path]
	if !ok {
		return []Reason{ReasonPathNotInDiff}
	}
	if len(file.Hunks) == 0 {
		return []Reason{ReasonNoHunk}
	}
	inside := false
	for _, h := range file.Hunks {
		if start >= h.Start && end <= h.End {
			inside = true
			break
		}
	}
	if !inside {
		return []Reason{ReasonOutsideHunk}
	}
	for n := start; n <= end; n++ {
		if file.Added[n] {
			return nil
		}
	}
	return []Reason{ReasonNoAddedLine}
}

// validPath는 저장소 안 상대 경로만 통과시킨다.
func validPath(p string) bool {
	if len(p) > maxPathBytes || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) || !utf8.ValidString(p) {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return false
		}
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// normalizeEvidence는 오름차순으로 정렬하고 중복을 없앤다.
func normalizeEvidence(in []int) []int {
	out := append([]int(nil), in...)
	sort.Ints(out)
	uniq := make([]int, 0, len(out))
	for _, n := range out {
		if len(uniq) == 0 || n != uniq[len(uniq)-1] {
			uniq = append(uniq, n)
		}
	}
	return uniq
}

// mergeChanged는 두 Sanitize 결과의 종류를 합친다. 순서는 Sanitize와 같다.
func mergeChanged(a, b []string) []string {
	var out []string
	for _, name := range []string{SanitizedMention, SanitizedImage, SanitizedLink, SanitizedHTML} {
		if contains(a, name) || contains(b, name) {
			out = append(out, name)
		}
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
