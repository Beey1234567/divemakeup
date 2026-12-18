package grounding

import (
	"fmt"
	"strings"

	"github.com/web-casa/divemakeup/internal/domain"
)

// DeicticResult captures pointer-anchored context resolved from spoken/typed deictic pronouns
// or whole-page overview scope (v0.5.1 Batch 2.3).
type DeicticResult struct {
	WholePage         bool
	HasDeictic        bool
	Resolved          bool
	RedactedSensitive bool
	Element           *Element
	ContextNote       string
	EnrichedPrompt    string
}

var deicticTokensEN = []string{
	"this", "that", "here", "these", "those", "it",
}

var deicticTokensZH = []string{
	"这个", "这里", "那个", "那里", "这儿", "那儿", "这边", "那边", "此处", "这里面",
}

var wholePagePhrasesZH = []string{
	"整个屏幕", "全屏", "整个页面", "整个界面", "这一页", "这页", "当前屏幕", "当前页面",
	"全局", "总结一下屏幕", "帮我看下屏幕", "屏幕上有什么",
}

var wholePagePhrasesEN = []string{
	"whole screen", "entire screen", "full screen", "whole page", "entire page",
	"on my screen", "summarize this screen", "screen overview", "page overview",
}

var localTargetQualifiersZH = []string{
	"按钮", "输入框", "文本框", "图标", "菜单", "开关", "链接", "光标", "鼠标", "指针",
	"左上角", "右上角", "左下角", "右下角", "左边", "右边", "上面", "下面", "旁边",
	"这个", "这里", "那个", "那里", "这儿", "那儿",
}

var localTargetQualifiersEN = []string{
	"button", "input", "textbox", "icon", "menu", "toggle", "link", "cursor", "mouse", "pointer",
	"top left", "top right", "bottom left", "bottom right", "under my", "pointing at",
}

// IsWholePageIntent detects whether prompt requests a whole-screen/whole-page overview rather than
// targeting a specific UI control under the mouse cursor. Explicitly excludes queries containing
// local object/positional qualifiers or pointer phrases (Codex P1-14 / Pi P2-2).
func IsWholePageIntent(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	matchedWhole := false
	for _, p := range wholePagePhrasesZH {
		if strings.Contains(lower, p) {
			matchedWhole = true
			break
		}
	}
	if !matchedWhole {
		for _, p := range wholePagePhrasesEN {
			if strings.Contains(lower, p) {
				matchedWhole = true
				break
			}
		}
	}
	if !matchedWhole {
		return false
	}
	for _, q := range localTargetQualifiersZH {
		if strings.Contains(lower, q) {
			return false
		}
	}
	for _, q := range localTargetQualifiersEN {
		if strings.Contains(lower, q) {
			return false
		}
	}
	return true
}

// ContainsDeicticReference checks whether prompt contains an English or Chinese deictic reference
// that benefits from anchoring to the UI control currently under the user's live mouse pointer.
func ContainsDeicticReference(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	for _, zh := range deicticTokensZH {
		if strings.Contains(lower, zh) {
			return true
		}
	}
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	})
	for _, f := range fields {
		for _, tok := range deicticTokensEN {
			if f == tok {
				return true
			}
		}
	}
	return false
}

// ResolveDeicticReference evaluates whole-page overview intent BEFORE deictic early return,
// preserves HitTest sensitive-control redaction in ALL modes, and anchors deictic words
// ("this/that/here/这个/这里") to the read-only AX element under cursorPt (v0.5.1 Batch 2.3).
func ResolveDeicticReference(prompt string, cursorPt domain.Point, elements []Element) DeicticResult {
	wholePage := IsWholePageIntent(prompt)
	res := DeicticResult{
		WholePage:      wholePage,
		HasDeictic:     ContainsDeicticReference(prompt),
		EnrichedPrompt: prompt,
	}
	if !wholePage && !res.HasDeictic {
		return res
	}
	el, err := HitTest(cursorPt, elements)
	if err == ErrHitTestSensitiveTarget {
		res.RedactedSensitive = true
		res.ContextNote = "[Cursor target: redacted sensitive/password control]"
		res.EnrichedPrompt = prompt + "\n" + res.ContextNote
		return res
	}
	if wholePage {
		res.ContextNote = "[Scope: whole-screen overview requested; do not restrict focus to cursor element]"
		res.EnrichedPrompt = prompt + "\n" + res.ContextNote
		return res
	}
	if err != nil || el == nil {
		return res
	}
	res.Resolved = true
	res.Element = el
	role := strings.TrimSpace(el.Role)
	if role == "" {
		role = "control"
	}
	name := strings.TrimSpace(el.Name)
	center := el.Center()
	if name != "" {
		res.ContextNote = fmt.Sprintf("[Cursor target: %s %q at (%.0f, %.0f)]", role, name, center.X, center.Y)
	} else {
		res.ContextNote = fmt.Sprintf("[Cursor target: %s at (%.0f, %.0f)]", role, center.X, center.Y)
	}
	res.EnrichedPrompt = prompt + "\n" + res.ContextNote
	return res
}
