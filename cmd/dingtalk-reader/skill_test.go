package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var skillUsageByName = map[string]string{
	"sync":          syncUsage,
	"status":        statusUsage,
	"conversations": conversationsUsage,
	"unread":        unreadUsage,
	"contacts":      contactsUsage,
	"members":       membersUsage,
	"messages":      messagesUsage,
	"search":        searchUsage,
	"message":       messageUsage,
	"schema":        schemaUsage,
	"sql":           sqlUsage,
	"version":       versionUsage,
}

var skillCommandLine = regexp.MustCompile(`^  (\S+(?: \[[^\]]+\])?)\s+(.+)$`)
var skillSplit = regexp.MustCompile(`\s{2,}`)

func skillBlock(text, marker string) []string {
	idx := strings.Index(text, marker)
	if idx < 0 {
		return nil
	}
	lines := strings.Split(text[idx+len(marker):], "\n")
	out := []string{}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			break
		}
		out = append(out, line)
	}
	return out
}

func skillSynopsis(name string) string {
	usage, ok := skillUsageByName[name]
	if !ok {
		return name
	}
	parts := []string{}
	for _, line := range skillBlock(usage, "用法:\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimPrefix(line, "dingtalk-reader ")
		parts = append(parts, line)
	}
	if len(parts) == 0 {
		return name
	}
	return strings.Join(parts, " | ")
}

func renderSkillDoc() string {
	rootLines := strings.Split(rootUsage, "\n")
	title := strings.TrimSpace(rootLines[0])
	cmdBullets := []string{}
	for _, line := range skillBlock(rootUsage, "命令:\n") {
		m := skillCommandLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		cmdBullets = append(cmdBullets, "- `dingtalk-reader "+skillSynopsis(m[1])+"` — "+strings.TrimSpace(m[2]))
	}
	flagBullets := []string{}
	for _, line := range skillBlock(globalHelp, "全局参数:\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "-") {
			continue
		}
		parts := skillSplit.Split(trimmed, 2)
		if len(parts) != 2 {
			continue
		}
		flagBullets = append(flagBullets, "- `"+strings.TrimSpace(parts[0])+"` "+strings.TrimSpace(parts[1]))
	}
	outputLines := []string{}
	for _, line := range strings.Split(globalHelp, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "输出统一为") || strings.HasPrefix(trimmed, "退出码:") {
			outputLines = append(outputLines, "- "+trimmed)
		}
	}
	workflows := []string{}
	for _, line := range skillBlock(rootUsage, "常见组合:\n") {
		workflows = append(workflows, strings.TrimSpace(line))
	}
	if len(workflows) > 10 {
		workflows = workflows[:10]
	}
	var b strings.Builder
	b.WriteString("---\nname: dingtalk-reader\ndescription: ")
	b.WriteString(defaultDescription + "查询命令默认自动同步，输出 TOON。\n")
	b.WriteString("---\n\n")
	b.WriteString("# dingtalk-reader\n\n")
	b.WriteString("`" + title + "`\n\n")
	b.WriteString("## 命令速查\n")
	for _, line := range cmdBullets {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n## 全局参数\n")
	for _, line := range flagBullets {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n## 输出与行为\n")
	for _, line := range outputLines {
		b.WriteString(line + "\n")
	}
	b.WriteString("- 查询命令默认自动同步（无锁指纹快检，源库变化时加锁重建；离线无源库时降级只读已有快照）；`--no-sync` 跳过自动同步，`sync --force` 强制重建。\n")
	b.WriteString("- 列表默认 300 字、单条与上下文默认 1000 字截断，`--full` 关闭；`--fields` 追加字段或 `all`。\n")
	b.WriteString("- 长消息正文用 `message <cid> <mid> --body-only` 输出纯多行正文；引用链用 `message <cid> <mid> --quote-chain`。\n")
	b.WriteString("- 批量能力：`messages cid1,cid2` 或 `--cid cid1,cid2`、`contacts 张三 李四`、`search 词1 词2 --any`。\n")
	b.WriteString("\n## 常用工作流\n```\n")
	for _, line := range workflows {
		b.WriteString(line + "\n")
	}
	b.WriteString("```\n")
	return b.String()
}

func TestSkillDoc(t *testing.T) {
	got := renderSkillDoc()
	path := filepath.Join("..", "..", "SKILL.md")
	if os.Getenv("UPDATE_SKILL") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 SKILL.md 失败: %v", err)
	}
	if string(want) != got {
		t.Fatalf("SKILL.md 已漂移，运行 make skill 重新生成")
	}
	if lines := strings.Count(got, "\n"); lines > 60 {
		t.Fatalf("SKILL.md 超过 60 行: %d", lines)
	}
}
