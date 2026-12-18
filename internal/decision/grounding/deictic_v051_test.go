package grounding

import (
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestV051Batch2DeicticWholePageVsLocalAndSensitive(t *testing.T) {
	saveBtn := Element{
		Role:      "button",
		Name:      "Save",
		Bounds:    domain.Rect{X: 100, Y: 100, Width: 80, Height: 32},
		Sensitive: false,
	}
	pwdField := Element{
		Role:      "textfield",
		Name:      "Master Password",
		Bounds:    domain.Rect{X: 300, Y: 100, Width: 200, Height: 32},
		Sensitive: true,
	}
	elements := []Element{saveBtn, pwdField}

	// 1. Whole-page overview without deictic pronoun still triggers WholePage=true (evaluated before !HasDeictic).
	res := ResolveDeicticReference("帮我总结一下整个屏幕", domain.Point{X: 120, Y: 110}, elements)
	if !res.WholePage {
		t.Fatalf("expected WholePage=true for whole-screen overview prompt, got %+v", res)
	}
	if res.RedactedSensitive {
		t.Fatalf("unexpected sensitive redaction on non-sensitive button")
	}
	if !strings.Contains(res.EnrichedPrompt, "whole-screen overview") {
		t.Fatalf("expected whole-screen scope note, got %q", res.EnrichedPrompt)
	}

	// 2. English whole-page overview.
	resEN := ResolveDeicticReference("Please give me a screen overview", domain.Point{X: 120, Y: 110}, elements)
	if !resEN.WholePage {
		t.Fatalf("expected WholePage=true for English screen overview, got %+v", resEN)
	}

	// 3. Query with local/positional qualifier MUST NOT be misclassified as WholePage.
	resLocal := ResolveDeicticReference("整个屏幕左上角这个按钮是干嘛的", domain.Point{X: 120, Y: 110}, elements)
	if resLocal.WholePage {
		t.Fatalf("expected WholePage=false when local/positional qualifiers are present, got %+v", resLocal)
	}
	if !resLocal.HasDeictic || !resLocal.Resolved || resLocal.Element == nil || resLocal.Element.Name != "Save" {
		t.Fatalf("expected cursor target Save button, got %+v", resLocal)
	}

	// 4. Sensitive control under cursor MUST remain redacted fail-closed even for whole-page prompt.
	resSensWhole := ResolveDeicticReference("Summarize this screen please", domain.Point{X: 350, Y: 115}, elements)
	if !resSensWhole.RedactedSensitive {
		t.Fatalf("expected RedactedSensitive=true on password field even for whole-page prompt, got %+v", resSensWhole)
	}
	if strings.Contains(resSensWhole.EnrichedPrompt, "Master Password") {
		t.Fatalf("ZERO-SECRET VIOLATION: sensitive element name leaked into enriched prompt: %q", resSensWhole.EnrichedPrompt)
	}
}
