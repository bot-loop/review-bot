package main

import "testing"

func TestIsRuleFile(t *testing.T) {
	rules := []string{
		"AGENTS.md", "pkg/deep/AGENTS.override.md", "CLAUDE.md", "a/CLAUDE.local.md", "GEMINI.md",
		"tools/x/SKILL.md", ".cursorrules", "a/.windsurfrules", ".clinerules", ".mcp.json",
		"a/b/.gitattributes", "docs/CODEOWNERS", ".pre-commit-config.yaml",
		".claude/settings.json", "a/.codex/c.toml", ".cursor/x", "a/b/.agents/y", ".gemini/z",
		".githooks/pre-commit", "web/.husky/pre-push",
		".github/workflows/ci.yml", "rules/review.yaml", "skills/s/run.sh", "hooks/pre.sh", "prompts/p.txt",
		// 대소문자
		"agents.MD", "A/Claude.md", ".GitHub/x", "Rules/a.md", ".Claude/x",
		// 폴더를 심볼릭 링크·서브모듈로 바꾼 경우
		".claude", "a/.husky", "rules",
	}
	for _, p := range rules {
		if !isRuleFile(p) {
			t.Errorf("isRuleFile(%q) = false", p)
		}
	}
	for _, p := range []string{
		"web/src/hooks/useX.ts", "docs/rules/a.md", "a/skills/x", "a/prompts/x", "a/.github/x",
		"README.md", "AGENTS.md.bak", "MYAGENTS.md", "rulesx/a", "claude/settings.json",
	} {
		if isRuleFile(p) {
			t.Errorf("isRuleFile(%q) = true", p)
		}
	}
}
