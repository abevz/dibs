package core

import (
	"fmt"
	"strings"
)

const (
	EventTypeCorrectionRecorded = "correction_recorded"
	CorrectionTargetNote        = "note"
	CorrectionTargetEvent       = "event"
)

// CreateCorrectionRequest describes an append-only correction to issue history.
type CreateCorrectionRequest struct {
	TargetKind     string `json:"target_kind"`
	TargetID       string `json:"target_id"`
	Reason         string `json:"reason"`
	Body           string `json:"body"`
	Actor          string `json:"actor"`
	InvocationMode string `json:"invocation_mode,omitempty"`
	OperationID    string `json:"operation_id,omitempty"`
}

// CorrectionPayload is the content of a correction_recorded event.
type CorrectionPayload struct {
	TargetKind     string `json:"target_kind"`
	TargetID       string `json:"target_id"`
	Reason         string `json:"reason"`
	Body           string `json:"body"`
	InvocationMode string `json:"invocation_mode,omitempty"`
}

// Correction is the read-time projection attached to a superseded entry.
type Correction struct {
	EventID    string `json:"event_id"`
	Sequence   int64  `json:"sequence,omitempty"`
	TargetKind string `json:"target_kind"`
	TargetID   string `json:"target_id"`
	Actor      string `json:"actor"`
	Reason     string `json:"reason"`
	Body       string `json:"body"`
	CreatedAt  string `json:"created_at"`
}

// ValidateCreateCorrection checks inputs shared by all entry points.
func ValidateCreateCorrection(req CreateCorrectionRequest) error {
	if req.TargetKind != CorrectionTargetNote && req.TargetKind != CorrectionTargetEvent {
		return fmt.Errorf("target_kind must be note or event")
	}
	if strings.TrimSpace(req.TargetID) == "" || strings.TrimSpace(req.Reason) == "" ||
		strings.TrimSpace(req.Body) == "" || strings.TrimSpace(req.Actor) == "" {
		return fmt.Errorf("target_id, reason, body, and actor are required")
	}
	if _, err := NormalizeInvocationMode(req.InvocationMode); err != nil {
		return err
	}
	return ValidateOperationID(req.OperationID)
}
