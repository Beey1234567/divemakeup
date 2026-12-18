package uiclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/dsl"
	"github.com/web-casa/divemakeup/internal/ipc"
)

const (
	defaultHeartbeatInterval = 5 * time.Second
	maxReplayAnnotationsStep = 32
)

// LocalLLMStatus reports sanitized status of dive-launcher's managed local llama-server engine.
type LocalLLMStatus struct {
	PackageFlavor    string
	RuntimeInstalled bool
	Running          bool
	LoopbackBaseURL  string
	LoadedModelID    string
	ServedAlias      string
	AcceleratorLabel string
	DownloadedModels []string
	DownloadingID    string
	DownloadPercent  int
	DownloadStatus   string
	ErrorText        string
}

// LauncherState is the sanitized mode status returned by dive-launcher's local control socket.
type LauncherState struct {
	Mode             string
	BrokerTicketPath string
	ApprovalPID      int
	BrokerReady      bool
	Detail           string
	LocalLLM         *LocalLLMStatus
}

// BrokerStatus is the sanitized broker readiness snapshot visible to RoleUI.
type BrokerStatus struct {
	SessionID       string
	Epoch           uint64
	MonitorHealthy  bool
	ApprovalReady   bool
	SupervisorReady bool
	Draining        bool
	LedgerHasOwned  bool
}

// TaskItem is a read-only durable task summary for the Native GPU Replay picker.
type TaskItem struct {
	ID            string
	Title         string
	Status        string
	SpokenSummary string
	ResumeNote    string
	UpdatedAtMs   int64
}

// TaskStepItem is a sanitized, validated Replay step returned by SafetyBroker.
type TaskStepItem struct {
	Seq         int
	ActionID    string
	ActionKind  string
	Summary     string
	Outcome     string
	Verified    bool
	LatencyMS   float64
	Annotations []dsl.AnnotationCommand
}

// TaskStepsPage is one bounded page of validated Replay steps.
type TaskStepsPage struct {
	TaskID  string
	Steps   []TaskStepItem
	HasMore bool
}

// VFSFile is a read-only VFS document retrieved via broker ACLs.
type VFSFile struct {
	Path     string
	Scope    string
	Content  string
	Revision int64
}

// StopResult confirms broker-wide epoch revocation triggered by UI emergency stop.
type StopResult struct {
	OldEpoch   uint64
	NewEpoch   uint64
	CleanupErr string
}

// LauncherClient is the narrow, strictly read-only/intent-only IPC client used by cmd/dive
// to communicate with cmd/dive-launcher's local control socket (ADR-0004).
// It intentionally exposes ZERO write, lease, proposal, approval, provisioning, or store mutation calls.
type LauncherClient struct {
	mu       sync.Mutex
	client   *ipc.Client
	hbCancel context.CancelFunc
	closed   bool
}

// DialLauncherTicket consumes a one-shot 0600 RoleUI ticket provisioned by dive-launcher,
// verifies RoleUI, connects over authenticated AF_UNIX IPC, zeroes the in-memory secret,
// and starts a background heartbeat below the 15s idle deadline.
func DialLauncherTicket(ctx context.Context, ticketPath string) (*LauncherClient, error) {
	ticket, secret, err := ipc.ConsumeTicketFile(ticketPath)
	if err != nil {
		return nil, fmt.Errorf("uiclient: consume launcher ticket: %w", err)
	}
	defer clear(secret)
	if ticket.Role != domain.RoleUI {
		return nil, fmt.Errorf("uiclient: launcher ticket role %q is not ui", ticket.Role)
	}
	return newLauncherClient(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
}

// DialLauncherTicketPointer waits for dive-launcher's atomic non-secret pointer file,
// deletes it immediately, and dials via DialLauncherTicket (zero-race GUI startup).
func DialLauncherTicketPointer(ctx context.Context, pointerPath string, waitTimeout time.Duration) (*LauncherClient, error) {
	ticketPath, err := ipc.WaitAndConsumeTicketPointer(ctx, pointerPath, waitTimeout)
	if err != nil {
		return nil, fmt.Errorf("uiclient: wait launcher ticket pointer: %w", err)
	}
	return DialLauncherTicket(ctx, ticketPath)
}

func newLauncherClient(ctx context.Context, socketPath, principalID string, secret []byte) (*LauncherClient, error) {
	c, err := ipc.Dial(ctx, socketPath, principalID, secret)
	if err != nil {
		return nil, fmt.Errorf("uiclient: dial launcher control IPC: %w", err)
	}
	hbCtx, hbCancel := context.WithCancel(context.Background())
	c.StartHeartbeat(hbCtx, defaultHeartbeatInterval)
	return &LauncherClient{
		client:   c,
		hbCancel: hbCancel,
	}, nil
}

// Status queries dive-launcher's current operating mode ("tutor" or "controlled_exec").
func (lc *LauncherClient) Status(ctx context.Context) (LauncherState, error) {
	return lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "status"})
}

// EnableExecution requests dive-launcher to start the controlled-execution plane ONLY when
// the user explicitly acknowledged the in-UI double-confirmation consent banner.
func (lc *LauncherClient) EnableExecution(ctx context.Context, consentAck bool) (LauncherState, error) {
	if !consentAck {
		return LauncherState{}, errors.New("uiclient: explicit user consent acknowledgement required")
	}
	return lc.sendIntent(ctx, ipc.UserIntentRequest{
		Action:              "enable_execution",
		ConsentAcknowledged: true,
	})
}

// DisableExecution requests dive-launcher to gracefully shut down controlled execution
// and return to pure read-only Tutor mode.
func (lc *LauncherClient) DisableExecution(ctx context.Context) (LauncherState, error) {
	return lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "disable_execution"})
}

// EmergencyStop notifies dive-launcher to immediately trigger broker emergency revocation.
func (lc *LauncherClient) EmergencyStop(ctx context.Context) (LauncherState, error) {
	return lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "emergency_stop"})
}

// LocalLLMStatus queries dive-launcher's managed local inference engine status and downloaded models.
func (lc *LauncherClient) LocalLLMStatus(ctx context.Context) (LocalLLMStatus, error) {
	st, err := lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "local_llm_status"})
	if err != nil {
		return LocalLLMStatus{}, err
	}
	if st.LocalLLM != nil {
		return *st.LocalLLM, nil
	}
	return LocalLLMStatus{PackageFlavor: "thin"}, nil
}

// LocalLLMDownload requests dive-launcher to download a curated GGUF+mmproj vision model.
func (lc *LauncherClient) LocalLLMDownload(ctx context.Context, modelID string, useMirror bool) (LocalLLMStatus, error) {
	st, err := lc.sendIntent(ctx, ipc.UserIntentRequest{
		Action:    "local_llm_download",
		ModelID:   strings.TrimSpace(modelID),
		UseMirror: useMirror,
	})
	if err != nil {
		return LocalLLMStatus{}, err
	}
	if st.LocalLLM != nil {
		return *st.LocalLLM, nil
	}
	return LocalLLMStatus{PackageFlavor: "thin"}, nil
}

// LocalLLMCancelDownload cancels an in-progress local model download cleanly.
func (lc *LauncherClient) LocalLLMCancelDownload(ctx context.Context) (LocalLLMStatus, error) {
	st, err := lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "local_llm_cancel"})
	if err != nil {
		return LocalLLMStatus{}, err
	}
	if st.LocalLLM != nil {
		return *st.LocalLLM, nil
	}
	return LocalLLMStatus{PackageFlavor: "thin"}, nil
}

// LocalLLMStart requests dive-launcher to launch the managed loopback-only llama-server process.
func (lc *LauncherClient) LocalLLMStart(ctx context.Context, modelID, customGGUF, customMMProj, accelerator string, port, contextSize int) (LocalLLMStatus, error) {
	st, err := lc.sendIntent(ctx, ipc.UserIntentRequest{
		Action:           "local_llm_start",
		ModelID:          strings.TrimSpace(modelID),
		CustomGGUFPath:   strings.TrimSpace(customGGUF),
		CustomMMProjPath: strings.TrimSpace(customMMProj),
		Accelerator:      strings.TrimSpace(accelerator),
		Port:             port,
		ContextSize:      contextSize,
	})
	if err != nil {
		return LocalLLMStatus{}, err
	}
	if st.LocalLLM != nil {
		return *st.LocalLLM, nil
	}
	return LocalLLMStatus{PackageFlavor: "thin"}, nil
}

// LocalLLMStop requests dive-launcher to gracefully stop the managed llama-server child process.
func (lc *LauncherClient) LocalLLMStop(ctx context.Context) (LocalLLMStatus, error) {
	st, err := lc.sendIntent(ctx, ipc.UserIntentRequest{Action: "local_llm_stop"})
	if err != nil {
		return LocalLLMStatus{}, err
	}
	if st.LocalLLM != nil {
		return *st.LocalLLM, nil
	}
	return LocalLLMStatus{PackageFlavor: "thin"}, nil
}

func (lc *LauncherClient) sendIntent(ctx context.Context, req ipc.UserIntentRequest) (LauncherState, error) {
	lc.mu.Lock()
	c := lc.client
	closed := lc.closed
	lc.mu.Unlock()
	if closed || c == nil {
		return LauncherState{}, errors.New("uiclient: launcher client closed")
	}
	var resp ipc.UserIntentResponse
	if err := c.Call(ctx, ipc.MsgUserIntent, req, &resp); err != nil {
		return LauncherState{}, err
	}
	out := LauncherState{
		Mode:             resp.Mode,
		BrokerTicketPath: resp.BrokerTicketPath,
		ApprovalPID:      resp.ApprovalPID,
		BrokerReady:      resp.BrokerReady,
		Detail:           resp.Detail,
	}
	if resp.LocalLLM != nil {
		out.LocalLLM = &LocalLLMStatus{
			PackageFlavor:    resp.LocalLLM.PackageFlavor,
			RuntimeInstalled: resp.LocalLLM.RuntimeInstalled,
			Running:          resp.LocalLLM.Running,
			LoopbackBaseURL:  resp.LocalLLM.LoopbackBaseURL,
			LoadedModelID:    resp.LocalLLM.LoadedModelID,
			ServedAlias:      resp.LocalLLM.ServedAlias,
			AcceleratorLabel: resp.LocalLLM.AcceleratorLabel,
			DownloadedModels: append([]string(nil), resp.LocalLLM.DownloadedModels...),
			DownloadingID:    resp.LocalLLM.DownloadingID,
			DownloadPercent:  resp.LocalLLM.DownloadPercent,
			DownloadStatus:   resp.LocalLLM.DownloadStatus,
			ErrorText:        resp.LocalLLM.ErrorText,
		}
	}
	return out, nil
}

// Done closes when the launcher IPC connection terminates.
func (lc *LauncherClient) Done() <-chan struct{} {
	lc.mu.Lock()
	c := lc.client
	lc.mu.Unlock()
	if c == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return c.Done()
}

// Close stops heartbeats and closes the launcher IPC connection cleanly.
func (lc *LauncherClient) Close() error {
	lc.mu.Lock()
	if lc.closed {
		lc.mu.Unlock()
		return nil
	}
	lc.closed = true
	cancel := lc.hbCancel
	c := lc.client
	lc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		return c.Close()
	}
	return nil
}

// BrokerReadClient is the strictly read-only + emergency-stop RoleUI client to SafetyBroker (ADR-0004).
// By static AST gate, this package NEVER references lease, proposal, approval, provisioning,
// or task/VFS write message constants.
type BrokerReadClient struct {
	mu       sync.Mutex
	client   *ipc.Client
	hbCancel context.CancelFunc
	closed   bool
}

// DialBrokerTicket consumes a broker-provisioned one-shot 0600 RoleUI ticket, verifies RoleUI,
// connects over mutually authenticated AF_UNIX IPC, zeroes the secret, and starts heartbeats.
func DialBrokerTicket(ctx context.Context, ticketPath string) (*BrokerReadClient, error) {
	ticket, secret, err := ipc.ConsumeTicketFile(ticketPath)
	if err != nil {
		return nil, fmt.Errorf("uiclient: consume broker ticket: %w", err)
	}
	defer clear(secret)
	if ticket.Role != domain.RoleUI {
		return nil, fmt.Errorf("uiclient: broker ticket role %q is not ui", ticket.Role)
	}
	return newBrokerReadClient(ctx, ticket.SocketPath, ticket.PrincipalID, secret)
}

func newBrokerReadClient(ctx context.Context, socketPath, principalID string, secret []byte) (*BrokerReadClient, error) {
	c, err := ipc.Dial(ctx, socketPath, principalID, secret)
	if err != nil {
		return nil, fmt.Errorf("uiclient: dial broker IPC: %w", err)
	}
	hbCtx, hbCancel := context.WithCancel(context.Background())
	c.StartHeartbeat(hbCtx, defaultHeartbeatInterval)
	return &BrokerReadClient{
		client:   c,
		hbCancel: hbCancel,
	}, nil
}

func (bc *BrokerReadClient) activeClient() (*ipc.Client, error) {
	bc.mu.Lock()
	defer bc.mu.Unlock()
	if bc.closed || bc.client == nil {
		return nil, errors.New("uiclient: broker read client closed")
	}
	return bc.client, nil
}

// Status returns sanitized broker readiness and epoch status.
func (bc *BrokerReadClient) Status(ctx context.Context) (BrokerStatus, error) {
	c, err := bc.activeClient()
	if err != nil {
		return BrokerStatus{}, err
	}
	var resp ipc.BrokerStatusResponse
	if err := c.Call(ctx, ipc.MsgBrokerStatus, nil, &resp); err != nil {
		return BrokerStatus{}, err
	}
	return BrokerStatus{
		SessionID:       resp.SessionID,
		Epoch:           resp.Epoch,
		MonitorHealthy:  resp.MonitorHealthy,
		ApprovalReady:   resp.ApprovalReady,
		SupervisorReady: resp.SupervisorReady,
		Draining:        resp.Draining,
		LedgerHasOwned:  resp.LedgerHasOwned,
	}, nil
}

// ListTasks returns read-only durable task summaries for the Replay picker.
func (bc *BrokerReadClient) ListTasks(ctx context.Context, limit int) ([]TaskItem, error) {
	c, err := bc.activeClient()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var resp ipc.TaskListResponse
	if err := c.Call(ctx, ipc.MsgTaskList, ipc.TaskListRequest{Limit: limit}, &resp); err != nil {
		return nil, err
	}
	out := make([]TaskItem, 0, len(resp.Tasks))
	for _, t := range resp.Tasks {
		out = append(out, TaskItem{
			ID:            t.ID,
			Title:         t.Title,
			Status:        t.Status,
			SpokenSummary: t.SpokenSummary,
			ResumeNote:    t.ResumeNote,
			UpdatedAtMs:   t.UpdatedAtMs,
		})
	}
	return out, nil
}

// ListTaskSteps fetches one bounded, sanitized page of historical Replay steps for taskID.
func (bc *BrokerReadClient) ListTaskSteps(ctx context.Context, taskID string, offset, limit int) (TaskStepsPage, error) {
	c, err := bc.activeClient()
	if err != nil {
		return TaskStepsPage{}, err
	}
	if strings.TrimSpace(taskID) == "" {
		return TaskStepsPage{}, errors.New("uiclient: taskID required")
	}
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var resp ipc.TaskStepsResponse
	if err := c.Call(ctx, ipc.MsgTaskSteps, ipc.TaskStepsRequest{
		TaskID: taskID,
		Offset: offset,
		Limit:  limit,
	}, &resp); err != nil {
		return TaskStepsPage{}, err
	}
	steps := make([]TaskStepItem, 0, len(resp.Steps))
	for _, st := range resp.Steps {
		steps = append(steps, TaskStepItem{
			Seq:         st.Seq,
			ActionID:    st.ActionID,
			ActionKind:  st.ActionKind,
			Summary:     st.Summary,
			Outcome:     st.Outcome.String(),
			Verified:    st.Verified,
			LatencyMS:   st.LatencyMS,
			Annotations: DecodeValidatedAnnotations(st.AnnotationsJSON),
		})
	}
	return TaskStepsPage{
		TaskID:  resp.TaskID,
		Steps:   steps,
		HasMore: resp.HasMore,
	}, nil
}

// ReadVFS reads one allowlisted read-only VFS document (e.g. notes.md or memory.md).
func (bc *BrokerReadClient) ReadVFS(ctx context.Context, path string) (VFSFile, error) {
	c, err := bc.activeClient()
	if err != nil {
		return VFSFile{}, err
	}
	var resp ipc.VFSFileResponse
	if err := c.Call(ctx, ipc.MsgVFSRead, ipc.VFSReadRequest{Path: path}, &resp); err != nil {
		return VFSFile{}, err
	}
	return VFSFile{
		Path:     resp.Path,
		Scope:    resp.Scope,
		Content:  resp.Content,
		Revision: resp.Revision,
	}, nil
}

// EmergencyStop triggers immediate broker-wide epoch revocation and held-input cleanup.
func (bc *BrokerReadClient) EmergencyStop(ctx context.Context, reason domain.RevocationReason, detail string) (StopResult, error) {
	c, err := bc.activeClient()
	if err != nil {
		return StopResult{}, err
	}
	var resp ipc.EmergencyStopResponse
	if err := c.Call(ctx, ipc.MsgEmergencyStop, ipc.EmergencyStopPayload{
		Reason: reason,
		Detail: detail,
	}, &resp); err != nil {
		return StopResult{}, err
	}
	return StopResult{
		OldEpoch:   resp.OldEpoch,
		NewEpoch:   resp.NewEpoch,
		CleanupErr: resp.CleanupErr,
	}, nil
}

// Done closes when the broker IPC connection terminates.
func (bc *BrokerReadClient) Done() <-chan struct{} {
	bc.mu.Lock()
	c := bc.client
	bc.mu.Unlock()
	if c == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return c.Done()
}

// ClearDataScope requests SafetyBroker to clear one strictly allowlisted user data scope
// (shared_memory, permanent_memory, task_notes, session_history, logs) ONLY when userConfirmed is true (ADR-0004 v0.3.2).
func (bc *BrokerReadClient) ClearDataScope(ctx context.Context, scope string, userConfirmed bool) (int64, error) {
	if !userConfirmed {
		return 0, errors.New("uiclient: explicit user confirmation required to clear data")
	}
	scope = strings.TrimSpace(scope)
	switch scope {
	case "shared_memory", "permanent_memory", "task_notes", "session_history", "logs":
	default:
		return 0, fmt.Errorf("uiclient: invalid data clear scope %q", scope)
	}
	bc.mu.Lock()
	c := bc.client
	closed := bc.closed
	bc.mu.Unlock()
	if closed || c == nil {
		return 0, errors.New("uiclient: broker read client closed")
	}
	var resp ipc.DataClearResponse
	if err := c.Call(ctx, ipc.MsgDataClear, ipc.DataClearRequest{
		Scope:         scope,
		UserConfirmed: true,
	}, &resp); err != nil {
		return 0, err
	}
	return resp.DeletedCount, nil
}

// Close stops heartbeats and closes the broker read IPC connection cleanly.
func (bc *BrokerReadClient) Close() error {
	bc.mu.Lock()
	if bc.closed {
		bc.mu.Unlock()
		return nil
	}
	bc.closed = true
	cancel := bc.hbCancel
	c := bc.client
	bc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if c != nil {
		return c.Close()
	}
	return nil
}

// DecodeValidatedAnnotations safely decodes and validates Replay step annotations using
// dsl.ValidateAnnotation, discarding any malformed or oversized entries fail-closed.
func DecodeValidatedAnnotations(raw string) []dsl.AnnotationCommand {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "null" {
		return nil
	}
	var parsed []dsl.AnnotationCommand
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) == 0 {
		return nil
	}
	out := make([]dsl.AnnotationCommand, 0, min(len(parsed), maxReplayAnnotationsStep))
	for _, cmd := range parsed {
		if len(out) >= maxReplayAnnotationsStep {
			break
		}
		valid, err := dsl.ValidateAnnotation(cmd)
		if err != nil {
			continue
		}
		out = append(out, valid)
	}
	return out
}
