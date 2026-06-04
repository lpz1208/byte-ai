package permission

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/super-individual/backend/internal/workspace"
)

// Request represents a permission request sent to the frontend via SSE.
type Request struct {
	ID         string `json:"id"`
	PipelineID string `json:"pipeline_id"`
	Permission string `json:"permission"` // "read", "edit", "shell", "external_directory"
	FilePath   string `json:"file_path"`  // target file path
	Operation  string `json:"operation"`  // human-readable description, e.g. "Write 2.3KB to src/App.vue"
	Timestamp  int64  `json:"timestamp"`
}

// Response represents the user's reply to a permission request.
type Response struct {
	RequestID string `json:"request_id"`
	Action    string `json:"action"`            // "allow_once", "allow_always", "deny"
	Message   string `json:"message,omitempty"` // User feedback when denying
}

// CorrectedError carries user feedback from a denied permission request.
// The AI agent receives this error and can adjust its approach based on the feedback.
type CorrectedError struct {
	Feedback string
}

func (e *CorrectedError) Error() string {
	return fmt.Sprintf("permission denied with feedback: %s", e.Feedback)
}

// RejectedError indicates a permission request was rejected by the user.
type RejectedError struct{}

func (e *RejectedError) Error() string {
	return "permission denied by user"
}

// pendingEntry holds a blocked permission request waiting for user response.
type pendingEntry struct {
	ch         chan *Response
	pipelineID string
	permission string // "read", "edit", "shell", "external_directory"
	filePath   string // target file path for rule matching
}

// Handler manages pending permission requests. It bridges the tool layer
// (which blocks on permission checks) and the SSE/HTTP layer (which delivers
// user decisions back).
//
// Handler supports:
//   - Rejection cascade: denying one request denies all pending in the same pipeline.
//   - Always cascade: "allow_always" auto-approves matching pending requests.
//   - User feedback: denying can carry a message returned to the AI as CorrectedError.
type Handler struct {
	// pending maps request IDs to blocked channels.
	pending map[string]*pendingEntry
	mu      sync.RWMutex

	// checker is the rule evaluator, used for always-cascade logic.
	checker *workspace.Checker

	// timeout is how long to wait for a user response before defaulting to deny.
	timeout time.Duration

	// OnRequest is called when a new permission request needs to be sent
	// to the frontend (typically via SSE). The handler does NOT manage the
	// transport itself — the caller wires this to the event system.
	OnRequest func(req *Request)
}

// NewHandler creates a new permission handler.
// The timeout parameter controls how long to wait for a user response.
func NewHandler(timeout time.Duration) *Handler {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &Handler{
		pending: make(map[string]*pendingEntry),
		timeout: timeout,
	}
}

// SetChecker sets the permission rule checker for always-cascade support.
func (h *Handler) SetChecker(checker *workspace.Checker) {
	h.checker = checker
}

// RequestPermission sends a permission request to the frontend and blocks
// until the user responds or the timeout expires.
//
// The caller should have already checked protected paths and external paths.
// This method is only called when the permission evaluator returns ActionAsk.
func (h *Handler) RequestPermission(ctx context.Context, req *Request) (*Response, error) {
	// Assign a unique ID
	if req.ID == "" {
		req.ID = uuid.New().String()
	}
	req.Timestamp = time.Now().UnixMilli()

	// Create a buffered channel for the response
	ch := make(chan *Response, 1)

	entry := &pendingEntry{
		ch:         ch,
		pipelineID: req.PipelineID,
		permission: req.Permission,
		filePath:   req.FilePath,
	}

	h.mu.Lock()
	h.pending[req.ID] = entry
	h.mu.Unlock()

	// Clean up on return
	defer func() {
		h.mu.Lock()
		delete(h.pending, req.ID)
		h.mu.Unlock()
	}()

	// Send the request to the frontend via callback
	if h.OnRequest != nil {
		h.OnRequest(req)
	}

	// Wait for response or timeout
	timeoutCtx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	select {
	case resp := <-ch:
		if resp == nil {
			return nil, fmt.Errorf("permission denied: no response")
		}
		if resp.Action == "deny" {
			if resp.Message != "" {
				return nil, &CorrectedError{Feedback: resp.Message}
			}
			return nil, &RejectedError{}
		}
		return resp, nil
	case <-timeoutCtx.Done():
		return nil, fmt.Errorf("permission request timed out after %v: %s on %s", h.timeout, req.Permission, req.FilePath)
	}
}

// ResolvePermission delivers a user's response to a pending permission request.
// This is called from the HTTP handler when the frontend posts a decision.
//
// Cascade behavior:
//   - "deny": rejects ALL pending requests in the same pipeline (rejection cascade).
//   - "allow_always": adds a rule and auto-approves matching pending requests.
func (h *Handler) ResolvePermission(resp *Response) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	entry, ok := h.pending[resp.RequestID]
	if !ok {
		return fmt.Errorf("no pending permission request with id %s", resp.RequestID)
	}

	switch resp.Action {
	case "deny":
		// Rejection cascade: deny the target, then deny all same-pipeline pending
		h.resolveDenyLocked(entry, resp)

	case "allow_always":
		// Always cascade: approve the target, add rule, auto-approve matching
		h.resolveAlwaysLocked(entry, resp)

	default:
		// "allow_once" — just resolve this single request
		h.sendResponse(entry.ch, resp)
	}

	return nil
}

// resolveDenyLocked handles the "deny" action with rejection cascade.
// Must be called with h.mu held.
func (h *Handler) resolveDenyLocked(entry *pendingEntry, resp *Response) {
	// Fail the target request
	if resp.Message != "" {
		h.sendResponse(entry.ch, &Response{
			RequestID: resp.RequestID,
			Action:    "deny",
			Message:   resp.Message,
		})
	} else {
		h.sendResponse(entry.ch, &Response{
			RequestID: resp.RequestID,
			Action:    "deny",
		})
	}
	delete(h.pending, resp.RequestID)

	// Cascade: reject all other pending requests in the same pipeline
	if entry.pipelineID == "" {
		return // No pipeline context, can't cascade
	}

	for id, item := range h.pending {
		if item.pipelineID != entry.pipelineID {
			continue
		}
		// Reject with RejectedError (no feedback for cascade)
		h.sendResponse(item.ch, &Response{
			RequestID: id,
			Action:    "deny",
		})
		delete(h.pending, id)
	}
}

// resolveAlwaysLocked handles the "allow_always" action with always cascade.
// Must be called with h.mu held.
func (h *Handler) resolveAlwaysLocked(entry *pendingEntry, resp *Response) {
	// Approve the target request
	h.sendResponse(entry.ch, resp)
	delete(h.pending, resp.RequestID)

	// Add the rule to the checker so future requests are auto-approved
	if h.checker != nil {
		h.checker.AddRule(workspace.Rule{
			Permission: entry.permission,
			Pattern:    entry.filePath,
			Action:     workspace.ActionAllow,
		})
	}

	// Also mark the specific permission+path in the session cache
	if h.checker != nil {
		h.checker.MarkAllowed(entry.permission, entry.filePath)
	}

	// Auto-approve matching pending requests in the same pipeline
	if entry.pipelineID == "" {
		return // No pipeline context, can't cascade
	}

	for id, item := range h.pending {
		if item.pipelineID != entry.pipelineID {
			continue
		}
		// Check if the new rule covers this pending request
		if h.checker != nil {
			rule := h.checker.Evaluate(item.permission, item.filePath)
			if rule.Action == workspace.ActionAllow {
				h.sendResponse(item.ch, &Response{
					RequestID: id,
					Action:    "allow_always",
				})
				delete(h.pending, id)
			}
		}
	}
}

// sendResponse delivers a response to a channel without blocking.
func (h *Handler) sendResponse(ch chan *Response, resp *Response) {
	select {
	case ch <- resp:
	default:
		// Channel has buffer of 1; this should not happen under normal operation
	}
}

// HasPending checks whether there is a pending request with the given ID.
func (h *Handler) HasPending(requestID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.pending[requestID]
	return ok
}

// PendingCount returns the number of pending permission requests.
func (h *Handler) PendingCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.pending)
}
