package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/ipc"
)

const (
	ServerName    = "divemakeup-mcp"
	ServerVersion = "0.5.1"
)

// Backend abstracts the authenticated local IPC channel to the single login-session SafetyBroker.
// By design, internal/mcpserver NEVER imports internal/broker, internal/executor, internal/store, or mygo.
type Backend interface {
	Status(ctx context.Context) (ipc.BrokerStatusResponse, error)
	AcquireLease(ctx context.Context, sessionID string) (ipc.LeaseResponse, error)
	ReleaseLease(ctx context.Context) (ipc.LeaseResponse, error)
	ProposeAction(ctx context.Context, proposal domain.ActionProposal) (domain.ActionResult, error)
	ListTasks(ctx context.Context, limit int) (ipc.TaskListResponse, error)
	CreateTask(ctx context.Context, req ipc.TaskCreateRequest) (ipc.TaskSummary, error)
	ReadVFS(ctx context.Context, path string) (ipc.VFSFileResponse, error)
	PatchVFS(ctx context.Context, req ipc.VFSPatchRequest) (ipc.VFSFileResponse, error)
}

// StatusInput is an empty request object for divemakeup_status.
type StatusInput struct{}

// LeaseInput requests or releases the exclusive broker write lease.
type LeaseInput struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"Optional explicit broker session ID to verify"`
}

// ProposeActionInput submits a bounded, typed desktop action proposal to SafetyBroker.
// Principal identity is NEVER accepted from MCP callers; SafetyBroker stamps ipc.VerifiedPrincipal.
type ProposeActionInput struct {
	ActionID       string   `json:"action_id" jsonschema:"Globally unique idempotency ID for this desktop action"`
	SessionID      string   `json:"session_id" jsonschema:"Active SafetyBroker session ID from divemakeup_status or divemakeup_acquire_lease"`
	Epoch          uint64   `json:"epoch" jsonschema:"Current SafetyBroker monotonic epoch"`
	ObservationID  string   `json:"observation_id" jsonschema:"Fresh observation snapshot ID grounding this action"`
	Kind           string   `json:"kind" jsonschema:"Action kind: move, click, double_click, right_click, drag, scroll, text, press, hotkey, release, focus_window"`
	X              float64  `json:"x,omitempty" jsonschema:"Target point X in desktop logical coordinates"`
	Y              float64  `json:"y,omitempty" jsonschema:"Target point Y in desktop logical coordinates"`
	EndX           float64  `json:"end_x,omitempty" jsonschema:"Drag end point X"`
	EndY           float64  `json:"end_y,omitempty" jsonschema:"Drag end point Y"`
	DeltaX         float64  `json:"delta_x,omitempty" jsonschema:"Horizontal scroll delta"`
	DeltaY         float64  `json:"delta_y,omitempty" jsonschema:"Vertical scroll delta"`
	Text           string   `json:"text,omitempty" jsonschema:"UTF-8 text to type for kind=text"`
	Keys           []string `json:"keys,omitempty" jsonschema:"Key tokens for kind=press or kind=hotkey"`
	MouseButton    string   `json:"mouse_button,omitempty" jsonschema:"Optional mouse button token: left, right, middle"`
	TargetWindowID string   `json:"target_window_id,omitempty" jsonschema:"Expected active window ID for TOCTOU verification"`
	DisplayID      string   `json:"display_id,omitempty" jsonschema:"Optional authorized display ID"`
	Summary        string   `json:"summary,omitempty" jsonschema:"Short human-readable summary shown in isolated approval dialog"`
}

// ProposeActionOutput returns the sanitized broker outcome (NEVER includes ChallengeNonce).
type ProposeActionOutput struct {
	ActionID         string `json:"action_id"`
	Epoch            uint64 `json:"epoch"`
	Outcome          string `json:"outcome"`
	ApprovalRequired bool   `json:"approval_required"`
	ChallengeID      string `json:"challenge_id,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// TaskListInput lists tasks owned by this authenticated MCP principal.
type TaskListInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum number of tasks to return (default 50, max 200)"`
}

// TaskCreateInput creates a new queued durable task owned by this authenticated MCP principal.
type TaskCreateInput struct {
	ID     string `json:"id" jsonschema:"Unique task identifier (e.g. task_123)"`
	Title  string `json:"title" jsonschema:"Short human-readable task title"`
	Prompt string `json:"prompt" jsonschema:"Task goal description"`
}

// VFSReadInput reads one allowlisted markdown VFS document via broker ACLs.
type VFSReadInput struct {
	Path string `json:"path" jsonschema:"Sandboxed virtual path: notes.md, memory.md, preferences.md, shared/memory.md, or task<ID>/notes.md"`
}

// VFSPatchInput patches an owned task note via broker ACLs (permanent/shared memory writes denied by default).
type VFSPatchInput struct {
	Path        string `json:"path" jsonschema:"Owned virtual path (e.g. task_123/notes.md)"`
	OldText     string `json:"old_text,omitempty" jsonschema:"Exact single-occurrence substring to replace; empty appends new_text"`
	NewText     string `json:"new_text" jsonschema:"Replacement or appended UTF-8 markdown text"`
	ExpectedRev int64  `json:"expected_rev,omitempty" jsonschema:"Optional expected VFS revision for optimistic concurrency"`
}

func boolPtr(v bool) *bool { return &v }

// NewServer constructs an official Go MCP SDK server exposing Dive Makeup's controlled Computer Use
// and task/VFS surfaces strictly through the authenticated broker Backend.
func NewServer(backend Backend) (*mcp.Server, error) {
	if backend == nil {
		return nil, errors.New("mcpserver: non-nil broker backend is required")
	}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    ServerName,
		Version: ServerVersion,
	}, nil)

	// NOTE: MCP ToolAnnotations are strictly non-authoritative UX hints for MCP clients;
	// SafetyBroker ALWAYS enforces authoritative risk classification, ACLs, and approvals server-side.
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_status",
		Description: "Inspect sanitized SafetyBroker session state, current epoch, takeover monitor health, and write lease owner.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ StatusInput) (*mcp.CallToolResult, ipc.BrokerStatusResponse, error) {
		res, err := backend.Status(ctx)
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_acquire_lease",
		Description: "Acquire the sole login-session desktop write lease from SafetyBroker. Automatically revoked on disconnect.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LeaseInput) (*mcp.CallToolResult, ipc.LeaseResponse, error) {
		res, err := backend.AcquireLease(ctx, in.SessionID)
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_release_lease",
		Description: "Explicitly release the active desktop write lease and revoke pending proposals.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ StatusInput) (*mcp.CallToolResult, ipc.LeaseResponse, error) {
		res, err := backend.ReleaseLease(ctx)
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_propose_action",
		Description: "Submit one versioned desktop action proposal to SafetyBroker. High-risk actions pause for isolated user approval; never returns approval secrets.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(true)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ProposeActionInput) (*mcp.CallToolResult, ProposeActionOutput, error) {
		if strings.TrimSpace(in.ActionID) == "" {
			return nil, ProposeActionOutput{}, errors.New("mcpserver: action_id is required")
		}
		if strings.TrimSpace(in.Kind) == "" {
			return nil, ProposeActionOutput{}, errors.New("mcpserver: kind is required")
		}
		prop := domain.ActionProposal{
			ActionID:      strings.TrimSpace(in.ActionID),
			SessionID:     strings.TrimSpace(in.SessionID),
			Epoch:         in.Epoch,
			ObservationID: strings.TrimSpace(in.ObservationID),
			Action: domain.Action{
				Kind:           domain.ActionKind(strings.TrimSpace(in.Kind)),
				TargetPoint:    domain.Point{X: in.X, Y: in.Y},
				EndPoint:       domain.Point{X: in.EndX, Y: in.EndY},
				DeltaX:         in.DeltaX,
				DeltaY:         in.DeltaY,
				Text:           in.Text,
				Keys:           in.Keys,
				MouseButton:    strings.TrimSpace(in.MouseButton),
				TargetWindowID: strings.TrimSpace(in.TargetWindowID),
				DisplayID:      strings.TrimSpace(in.DisplayID),
				Summary:        strings.TrimSpace(in.Summary),
			},
		}
		res, err := backend.ProposeAction(ctx, prop)
		if err != nil {
			return nil, ProposeActionOutput{}, err
		}
		return nil, ProposeActionOutput{
			ActionID:         res.ActionID,
			Epoch:            res.Epoch,
			Outcome:          outcomeName(res.Outcome),
			ApprovalRequired: res.ApprovalRequired,
			ChallengeID:      res.ChallengeID,
			Reason:           res.Reason,
		}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_task_list",
		Description: "List durable tasks owned by this authenticated MCP principal via SafetyBroker.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in TaskListInput) (*mcp.CallToolResult, ipc.TaskListResponse, error) {
		res, err := backend.ListTasks(ctx, in.Limit)
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_task_create",
		Description: "Create a queued durable task owned by this authenticated MCP principal via SafetyBroker.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in TaskCreateInput) (*mcp.CallToolResult, ipc.TaskSummary, error) {
		res, err := backend.CreateTask(ctx, ipc.TaskCreateRequest{
			ID:     strings.TrimSpace(in.ID),
			Title:  strings.TrimSpace(in.Title),
			Prompt: in.Prompt,
		})
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_vfs_read",
		Description: "Read an allowlisted sandboxed markdown VFS document subject to SafetyBroker principal ACLs.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in VFSReadInput) (*mcp.CallToolResult, ipc.VFSFileResponse, error) {
		res, err := backend.ReadVFS(ctx, in.Path)
		return nil, res, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "divemakeup_vfs_patch",
		Description: "Apply an atomic patch to an owned task note (task<ID>/notes.md). Writes to permanent/shared memory are denied by default.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in VFSPatchInput) (*mcp.CallToolResult, ipc.VFSFileResponse, error) {
		res, err := backend.PatchVFS(ctx, ipc.VFSPatchRequest{
			Path:        in.Path,
			OldText:     in.OldText,
			NewText:     in.NewText,
			ExpectedRev: in.ExpectedRev,
		})
		return nil, res, err
	})

	return srv, nil
}

func outcomeName(o domain.Outcome) string {
	switch o {
	case domain.OutcomeNotStarted:
		return "not_started"
	case domain.OutcomeSubmitted:
		return "submitted"
	case domain.OutcomeVerified:
		return "verified"
	case domain.OutcomeRejected:
		return "rejected"
	case domain.OutcomeFailed:
		return "failed"
	case domain.OutcomeUnknown:
		return "unknown"
	default:
		return fmt.Sprintf("unknown(%d)", int(o))
	}
}
