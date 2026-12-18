package domain

import "time"

// ShareMode explicitly declares what screen scope is authorized for outbound capture.
// The zero value (ShareDisabled) MUST ALWAYS fail closed so uninitialized or cleared
// requests can never implicitly capture any screen.
type ShareMode uint8

const (
	ShareDisabled ShareMode = iota
	SharePinnedDisplay
	ShareFollowActive
	ShareExplicitDisplays
	ShareSingleWindow
)

func (m ShareMode) String() string {
	switch m {
	case ShareDisabled:
		return "disabled"
	case SharePinnedDisplay:
		return "pinned_display"
	case ShareFollowActive:
		return "follow_active"
	case ShareExplicitDisplays:
		return "explicit_displays"
	case ShareSingleWindow:
		return "single_window"
	default:
		return "invalid"
	}
}

// PrincipalRole identifies the verified caller role assigned by the Safety Broker.
// Clients must never self-declare trusted roles.
type PrincipalRole string

const (
	RoleUI         PrincipalRole = "ui"
	RoleRuntime    PrincipalRole = "runtime"
	RoleMCP        PrincipalRole = "mcp"
	RoleApproval   PrincipalRole = "approval"
	RoleSupervisor PrincipalRole = "supervisor"
	RoleLauncher   PrincipalRole = "launcher"
)

// Outcome represents the six-state execution result semantics.
type Outcome uint8

const (
	OutcomeNotStarted Outcome = iota
	OutcomeRejected
	OutcomeSubmitted
	OutcomeVerified
	OutcomeFailed
	OutcomeUnknown
)

func (o Outcome) String() string {
	switch o {
	case OutcomeNotStarted:
		return "not_started"
	case OutcomeRejected:
		return "rejected"
	case OutcomeSubmitted:
		return "submitted"
	case OutcomeVerified:
		return "verified"
	case OutcomeFailed:
		return "failed"
	case OutcomeUnknown:
		return "unknown"
	default:
		return "invalid"
	}
}

// CanAutoRetry reports whether an action with this outcome may ever be retried automatically.
// Irreversible actions in OutcomeUnknown MUST NEVER be auto-retried.
func (o Outcome) CanAutoRetry(irreversible bool) bool {
	if irreversible && (o == OutcomeUnknown || o == OutcomeSubmitted) {
		return false
	}
	return o == OutcomeNotStarted || o == OutcomeFailed
}

// ActionRisk classifies the baseline deterministic risk level of a desktop action.
type ActionRisk uint8

const (
	RiskL0ReadOnly ActionRisk = iota
	RiskL1LowImpact
	RiskL2Interactive
	RiskL3HighRisk
)

func (r ActionRisk) String() string {
	switch r {
	case RiskL0ReadOnly:
		return "L0_read_only"
	case RiskL1LowImpact:
		return "L1_low_impact"
	case RiskL2Interactive:
		return "L2_interactive"
	case RiskL3HighRisk:
		return "L3_high_risk"
	default:
		return "unknown"
	}
}

// IntegrityLevel represents OS privilege elevation tier (Windows UIPI / macOS elevated targets).
type IntegrityLevel uint8

const (
	IntegrityUnknown IntegrityLevel = iota
	IntegrityLow
	IntegrityMedium
	IntegrityHigh
	IntegritySystem
)

// WindowIdentity uniquely identifies a live OS window instance to prevent PID/HWND reuse bugs.
type WindowIdentity struct {
	WindowID             string
	PID                  int
	ProcessStartUnixNano int64
	AppID                string
	Title                string
	Bounds               Rect
	Integrity            IntegrityLevel
	IsModal              bool
	IsSecureInput        bool
	SensitiveApp         bool
}

// SameInstance reports whether other refers to the exact same process and window instance,
// rejecting zero/invalid PID or missing process start timestamps.
func (w WindowIdentity) SameInstance(other WindowIdentity) bool {
	return w.WindowID != "" &&
		w.PID > 0 &&
		w.ProcessStartUnixNano > 0 &&
		w.WindowID == other.WindowID &&
		w.PID == other.PID &&
		w.ProcessStartUnixNano == other.ProcessStartUnixNano
}

// DisplayInfo describes a connected physical display.
type DisplayInfo struct {
	ID              string
	Name            string
	PhysicalBounds  Rect
	LogicalBounds   Rect
	ScaleFactor     float64
	RotationDegrees int
	IsPrimary       bool
}

// ObservationSnapshot is a versioned, privacy-filtered desktop observation.
type ObservationSnapshot struct {
	ObservationID      string
	SessionID          string
	Epoch              uint64
	DisplayRevision    uint64
	TargetRevision     uint64
	CapturedAt         time.Time
	Layout             CompositionLayout
	ActiveWindow       WindowIdentity
	FocusTargetWindow  *WindowIdentity // Optional broker-verified non-foreground target for ActionFocusWindow (v0.5.1 Batch 3.2).
	TopModalWindow     *WindowIdentity
	TargetRegionDigest string // visual hash around target point for pre-dispatch verification
	EncodedJPEG        []byte
	SelfPolluted       bool
	SensitiveRects     []Rect // Optional OverlayLocal DIP bounds of password/sensitive input controls (Pi Shard 2 P1-2)
}

// ActionKind enumerates controlled desktop write actions.
type ActionKind string

const (
	ActionMove        ActionKind = "move"
	ActionClick       ActionKind = "click"
	ActionDoubleClick ActionKind = "double_click"
	ActionRightClick  ActionKind = "right_click"
	ActionDrag        ActionKind = "drag"
	ActionScroll      ActionKind = "scroll"
	ActionPress       ActionKind = "press"
	ActionHotkey      ActionKind = "hotkey"
	ActionText        ActionKind = "text"
	ActionRelease     ActionKind = "release"
	ActionFocusWindow ActionKind = "focus_window"
)

// SpeedPreset controls logarithmic pointer movement pacing.
type SpeedPreset string

const (
	SpeedDeliberate SpeedPreset = "deliberate"
	SpeedBalanced   SpeedPreset = "balanced"
	SpeedFast       SpeedPreset = "fast"
)

// Action describes a concrete requested desktop action.
type Action struct {
	Kind           ActionKind
	DisplayID      string
	TileRect       Rect
	TargetPoint    Point
	EndPoint       Point // used by drag
	DeltaX         float64
	DeltaY         float64
	Speed          SpeedPreset
	Text           string
	Keys           []string
	MouseButton    string
	Hold           bool
	TargetWindowID string
	// TargetPID is strictly broker-authoritative (stamped by SafetyBroker after target verification
	// and before approval digest minting); proposers MUST leave it 0 (validateActionSyntax rejects non-zero).
	TargetPID    int
	Summary      string
	Irreversible bool
	BaseRisk     ActionRisk
}

// ActionProposal wraps an Action with strict epoch, observation, and policy versioning.
type ActionProposal struct {
	SessionID       string
	Epoch           uint64
	TurnID          string
	ActionID        string
	PrincipalID     string
	PrincipalRole   PrincipalRole
	ObservationID   string
	DisplayRevision uint64
	TargetRevision  uint64
	PolicyRevision  uint64
	Action          Action
	Deadline        time.Time
}

// ActionResult is the structured broker outcome returned after handling a proposal.
type ActionResult struct {
	ActionID         string
	Epoch            uint64
	Outcome          Outcome
	ApprovalRequired bool
	ChallengeID      string
	Reason           string
	SubmittedAt      time.Time
	CompletedAt      time.Time
}
