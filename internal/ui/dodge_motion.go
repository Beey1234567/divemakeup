package ui

import (
	"math"
	"strings"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	liveBarEdgeMarginPx   = 14.0
	liveBarDarwinNotchPad = 38.0
)

// ComputeLiveBarAnchor calculates the screen position for the floating LiveBar respecting
// WorkArea-first semantics (preserving menu bar & dock/taskbar exclusions), adding a conservative
// 38pt macOS notch/menu-bar inset ONLY when WorkArea is missing/invalid or coincides with full
// Bounds.Y, and clamping cleanly across negative multi-monitor coordinates and oversized panels.
func ComputeLiveBarAnchor(dock config.LiveBarDock, panelW, panelH float64, workArea, bounds domain.Rect, goos string) domain.Point {
	area := workArea
	workAreaValid := workArea.Valid()
	if !workAreaValid {
		if bounds.Valid() {
			area = bounds
		} else {
			area = domain.Rect{X: 0, Y: 0, Width: 1280, Height: 720}
		}
	}
	if math.IsNaN(panelW) || math.IsInf(panelW, 0) || panelW <= 0 {
		panelW = float64(liveBarWindowWidth)
	}
	if math.IsNaN(panelH) || math.IsInf(panelH, 0) || panelH <= 0 {
		panelH = float64(liveBarCompactH)
	}

	topInset := liveBarEdgeMarginPx
	if strings.EqualFold(strings.TrimSpace(goos), "darwin") {
		if !workAreaValid || (bounds.Valid() && workArea.Y <= bounds.Y+1) {
			topInset = liveBarDarwinNotchPad
		}
	}

	var x, y float64
	switch config.LiveBarDock(strings.ToLower(strings.TrimSpace(string(dock)))) {
	case config.LiveBarDockBottomCenter:
		x = area.X + (area.Width-panelW)/2
		y = area.Y + area.Height - panelH - liveBarEdgeMarginPx
	case config.LiveBarDockTopRight:
		x = area.X + area.Width - panelW - liveBarEdgeMarginPx
		y = area.Y + topInset
	case config.LiveBarDockTopLeft:
		x = area.X + liveBarEdgeMarginPx
		y = area.Y + topInset
	default: // top_center
		x = area.X + (area.Width-panelW)/2
		y = area.Y + topInset
	}

	// Clamp within area (handles negative multi-monitor coordinates and oversized panels safely).
	maxX := area.X + area.Width - panelW
	if maxX < area.X {
		x = area.X
	} else {
		if x < area.X {
			x = area.X
		}
		if x > maxX {
			x = maxX
		}
	}
	maxY := area.Y + area.Height - panelH
	if maxY < area.Y {
		y = area.Y
	} else {
		if y < area.Y {
			y = area.Y
		}
		if y > maxY {
			y = maxY
		}
	}
	return domain.Point{X: math.Round(x), Y: math.Round(y)}
}

// ComputeDodgePosition moves a floating LiveBar panel away from clickTarget right before an OS
// action lands near it, staying strictly inside workArea with a safe margin.
func ComputeDodgePosition(panelRect domain.Rect, clickTarget domain.Point, workArea domain.Rect) domain.Point {
	const margin = 24.0
	if !panelRect.Valid() || !workArea.Valid() || !clickTarget.Valid() {
		return domain.Point{X: panelRect.X, Y: panelRect.Y}
	}
	expanded := domain.Rect{
		X:      panelRect.X - margin,
		Y:      panelRect.Y - margin,
		Width:  panelRect.Width + 2*margin,
		Height: panelRect.Height + 2*margin,
	}
	if !expanded.Contains(clickTarget) {
		return domain.Point{X: panelRect.X, Y: panelRect.Y}
	}

	// Prefer dodging vertically opposite the target (top <-> bottom of workArea).
	midY := workArea.Y + workArea.Height/2
	var newY float64
	if clickTarget.Y < midY {
		newY = workArea.Y + workArea.Height - panelRect.Height - margin
	} else {
		newY = workArea.Y + margin
	}
	newX := panelRect.X
	if newX+panelRect.Width > workArea.X+workArea.Width-margin {
		newX = workArea.X + workArea.Width - panelRect.Width - margin
	}
	if newX < workArea.X {
		newX = workArea.X
	}
	if newY+panelRect.Height > workArea.Y+workArea.Height {
		newY = workArea.Y + workArea.Height - panelRect.Height
	}
	if newY < workArea.Y {
		newY = workArea.Y
	}
	return domain.Point{X: newX, Y: newY}
}

// AvoidRegionKind classifies UI obstacles for smart reply-card placement (v0.5.1 Batch 2.4).
type AvoidRegionKind uint8

const (
	RegionInputField AvoidRegionKind = iota
	RegionModal
	RegionContainer
)

// AvoidRegion pairs a screen rectangle with its semantic obstacle class.
type AvoidRegion struct {
	Rect domain.Rect
	Kind AvoidRegionKind
}

func intersectRect(a, b domain.Rect) domain.Rect {
	if !a.Valid() || !b.Valid() {
		return domain.Rect{}
	}
	x1 := math.Max(a.X, b.X)
	y1 := math.Max(a.Y, b.Y)
	x2 := math.Min(a.X+a.Width, b.X+b.Width)
	y2 := math.Min(a.Y+a.Height, b.Y+b.Height)
	if x2 <= x1 || y2 <= y1 {
		return domain.Rect{}
	}
	return domain.Rect{X: x1, Y: y1, Width: x2 - x1, Height: y2 - y1}
}

// ComputeSmartCardPlacement positions a reply/tip card inside workArea while avoiding active
// inputs and modals. Regions are intersected with workArea first (safe for multi-monitor setups),
// and ONLY non-modal RegionContainer regions covering >=65% of workArea are ignored (Codex P1-14).
func ComputeSmartCardPlacement(cardSize domain.Size, preferred domain.Point, avoidRegions []AvoidRegion, workArea domain.Rect) domain.Point {
	const pad = 12.0
	if !workArea.Valid() || !cardSize.Valid() {
		return preferred
	}
	clampPt := func(pt domain.Point) domain.Point {
		x, y := pt.X, pt.Y
		if math.IsNaN(x) || math.IsInf(x, 0) {
			x = workArea.X
		}
		if math.IsNaN(y) || math.IsInf(y, 0) {
			y = workArea.Y
		}
		maxX := workArea.X + workArea.Width - cardSize.Width
		if maxX < workArea.X {
			x = workArea.X
		} else {
			x = math.Max(workArea.X, math.Min(x, maxX))
		}
		maxY := workArea.Y + workArea.Height - cardSize.Height
		if maxY < workArea.Y {
			y = workArea.Y
		} else {
			y = math.Max(workArea.Y, math.Min(y, maxY))
		}
		return domain.Point{X: math.Round(x), Y: math.Round(y)}
	}

	workAreaPx := workArea.Width * workArea.Height
	activeObstacles := make([]domain.Rect, 0, len(avoidRegions))
	for _, r := range avoidRegions {
		clipped := intersectRect(r.Rect, workArea)
		if !clipped.Valid() {
			continue
		}
		if r.Kind == RegionContainer && workAreaPx > 0 && (clipped.Width*clipped.Height)/workAreaPx >= 0.65 {
			continue
		}
		activeObstacles = append(activeObstacles, clipped)
	}

	base := clampPt(preferred)
	if len(activeObstacles) == 0 {
		return base
	}

	overlapArea := func(pt domain.Point) float64 {
		card := domain.Rect{X: pt.X, Y: pt.Y, Width: cardSize.Width, Height: cardSize.Height}
		total := 0.0
		for _, ob := range activeObstacles {
			inter := intersectRect(card, ob)
			if inter.Valid() {
				total += inter.Width * inter.Height
			}
		}
		return total
	}
	if overlapArea(base) == 0 {
		return base
	}

	candidates := []domain.Point{
		base,
		clampPt(domain.Point{X: workArea.X + pad, Y: workArea.Y + pad}),
		clampPt(domain.Point{X: workArea.X + workArea.Width - cardSize.Width - pad, Y: workArea.Y + pad}),
		clampPt(domain.Point{X: workArea.X + pad, Y: workArea.Y + workArea.Height - cardSize.Height - pad}),
		clampPt(domain.Point{X: workArea.X + workArea.Width - cardSize.Width - pad, Y: workArea.Y + workArea.Height - cardSize.Height - pad}),
		clampPt(domain.Point{X: workArea.X + (workArea.Width-cardSize.Width)/2, Y: workArea.Y + pad}),
		clampPt(domain.Point{X: workArea.X + (workArea.Width-cardSize.Width)/2, Y: workArea.Y + workArea.Height - cardSize.Height - pad}),
	}
	for _, ob := range activeObstacles {
		candidates = append(candidates,
			clampPt(domain.Point{X: ob.X, Y: ob.Y - cardSize.Height - pad}),
			clampPt(domain.Point{X: ob.X, Y: ob.Y + ob.Height + pad}),
			clampPt(domain.Point{X: ob.X - cardSize.Width - pad, Y: ob.Y}),
			clampPt(domain.Point{X: ob.X + ob.Width + pad, Y: ob.Y}),
		)
	}

	best := base
	bestOverlap := overlapArea(base)
	bestDist := 0.0
	for _, c := range candidates {
		ov := overlapArea(c)
		d := math.Hypot(c.X-base.X, c.Y-base.Y)
		if ov < bestOverlap-1e-6 || (math.Abs(ov-bestOverlap) <= 1e-6 && d < bestDist) {
			best = c
			bestOverlap = ov
			bestDist = d
		}
	}
	return best
}

// InterpolatePolylineProgress computes progressive 60fps ink stroke vertices for Tutor whiteboard
// animations (progress in [0,1]). Rejects non-finite input vertices fail-safe and respects reduceMotion.
func InterpolatePolylineProgress(points []domain.Point, progress float64, reduceMotion bool) []domain.Point {
	clean := make([]domain.Point, 0, len(points))
	for _, p := range points {
		if p.Valid() {
			clean = append(clean, p)
		}
	}
	points = clean
	if len(points) <= 1 || reduceMotion || progress >= 1.0 {
		return append([]domain.Point(nil), points...)
	}
	if progress <= 0 || math.IsNaN(progress) {
		return []domain.Point{points[0]}
	}
	segLens := make([]float64, len(points)-1)
	totalLen := 0.0
	for i := 0; i < len(points)-1; i++ {
		d := math.Hypot(points[i+1].X-points[i].X, points[i+1].Y-points[i].Y)
		segLens[i] = d
		totalLen += d
	}
	if totalLen <= 1e-6 {
		return append([]domain.Point(nil), points...)
	}

	targetDist := totalLen * progress
	out := []domain.Point{points[0]}
	acc := 0.0
	for i, seg := range segLens {
		if acc+seg < targetDist {
			out = append(out, points[i+1])
			acc += seg
			continue
		}
		if seg <= 1e-6 {
			out = append(out, points[i+1])
			break
		}
		t := (targetDist - acc) / seg
		out = append(out, domain.Point{
			X: points[i].X + (points[i+1].X-points[i].X)*t,
			Y: points[i].Y + (points[i+1].Y-points[i].Y)*t,
		})
		break
	}
	return out
}

// AccessibilityTokens holds WCAG-friendly contrast and transparency overrides.
type AccessibilityTokens struct {
	SurfaceHex    string
	BorderHex     string
	TextPrimary   string
	BorderWidthPx float32
	Opacity       float32
}

// ResolveAccessibilityTokens adapts UI surface tokens when HighContrast or ReduceTransparency is active.
func ResolveAccessibilityTokens(highContrast, reduceTransparency bool) AccessibilityTokens {
	tok := AccessibilityTokens{
		SurfaceHex:    "#F7F6F2",
		BorderHex:     "#E5E7EB",
		TextPrimary:   "#111827",
		BorderWidthPx: 1,
		Opacity:       0.92,
	}
	if reduceTransparency {
		tok.Opacity = 1.0
	}
	if highContrast {
		tok.SurfaceHex = "#FFFFFF"
		tok.BorderHex = "#111827"
		tok.TextPrimary = "#000000"
		tok.BorderWidthPx = 2
		tok.Opacity = 1.0
	}
	return tok
}

// FormatAnnounceThenReveal implements privacy-safe "announce before reveal" for spoken/visible
// summaries of potentially private desktop content.
func FormatAnnounceThenReveal(categoryLabel, detail string, revealed bool) string {
	cat := strings.TrimSpace(categoryLabel)
	if cat == "" {
		cat = "Private content"
	}
	if !revealed {
		return cat + " detected (hidden — click or say reveal to inspect)"
	}
	return strings.TrimSpace(detail)
}
