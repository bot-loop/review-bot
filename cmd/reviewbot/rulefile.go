package main

import (
	"slices"
	"strings"
)

// 규칙 파일 목록(docs/design/tasks/rb-7.md 「규칙 파일」). 호출 파일은 PR이 바꿀 수 있어 입력으로 받지 않는다.
var (
	ruleFileNames = []string{
		"AGENTS.md", "AGENTS.override.md", "CLAUDE.md", "CLAUDE.local.md", "GEMINI.md", "SKILL.md",
		".cursorrules", ".windsurfrules", ".clinerules", ".mcp.json", ".gitattributes", "CODEOWNERS",
		".pre-commit-config.yaml",
	}
	ruleDirsAnyDepth = []string{".claude", ".codex", ".cursor", ".agents", ".gemini", ".githooks", ".husky"}
	ruleDirsAtRoot   = []string{".github", "rules", "skills", "hooks", "prompts"}
)

// isRuleFile은 저장소 루트 기준 경로가 규칙 파일인지 본다. 대소문자를 구분하지 않는다.
// 폴더 이름은 경로의 마지막 조각에도 맞춘다. 폴더를 심볼릭 링크나 서브모듈로 바꾸면
// 바뀐 경로가 폴더 이름 자체로 나오기 때문이다.
func isRuleFile(path string) bool {
	parts := strings.Split(path, "/")
	if containsFold(ruleFileNames, parts[len(parts)-1]) || containsFold(ruleDirsAtRoot, parts[0]) {
		return true
	}
	return slices.ContainsFunc(parts, func(p string) bool { return containsFold(ruleDirsAnyDepth, p) })
}

func containsFold(list []string, v string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, v) })
}
