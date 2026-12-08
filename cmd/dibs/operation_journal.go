package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/abevz/dibs/internal/config"
	"github.com/abevz/dibs/internal/core"
	"github.com/google/uuid"
)

type claimJournalRecord struct {
	OperatorOverride bool   `json:"operator_override,omitempty"`
	OverrideReason   string `json:"override_reason,omitempty"`
	OperationID      string `json:"operation_id"`
	Holder           string `json:"holder,omitempty"`
	TTLSeconds       int    `json:"ttl_seconds,omitempty"`
	SessionID        string `json:"session_id"`
	InvocationMode   string `json:"invocation_mode,omitempty"`
}

// journalClaimOperation records the complete replay fingerprint before send.
// Caller PID, actor, and other defaults can change between invocations.
func journalClaimOperation(target string, req core.ClaimRequest) (string, string, error) {
	dir, err := expandOperationJournalDir()
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create operation journal: %w", err)
	}
	path := claimRequestJournalPath(dir, target)
	previous, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return "", "", fmt.Errorf("read operation journal: %w", err)
	}
	payload, err := json.Marshal(claimJournalRecord{
		OperationID: req.OperationID, Holder: req.Holder, TTLSeconds: req.TTLSeconds,
		SessionID: req.SessionID, InvocationMode: req.InvocationMode,
		OperatorOverride: req.OperatorOverride, OverrideReason: req.OverrideReason,
	})
	if err != nil {
		return "", "", err
	}
	if err := writeJournalFile(path, string(payload)); err != nil {
		return "", "", err
	}
	return path, strings.TrimSpace(string(previous)), nil
}

func readJournaledClaimOperation(target string) (claimJournalRecord, string, error) {
	dir, err := expandOperationJournalDir()
	if err != nil {
		return claimJournalRecord{}, "", err
	}
	path := claimRequestJournalPath(dir, target)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		legacyPath := filepath.Join(dir, fmt.Sprintf("claim-%s.op", sanitizeJournalName(target)))
		legacyData, legacyErr := os.ReadFile(legacyPath)
		if os.IsNotExist(legacyErr) {
			return claimJournalRecord{}, path, nil
		}
		if legacyErr != nil {
			return claimJournalRecord{}, legacyPath, fmt.Errorf("read operation journal: %w", legacyErr)
		}
		return claimJournalRecord{OperationID: strings.TrimSpace(string(legacyData))}, legacyPath, nil
	}
	if err != nil {
		return claimJournalRecord{}, path, fmt.Errorf("read operation journal: %w", err)
	}
	var record claimJournalRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return claimJournalRecord{}, path, fmt.Errorf("invalid claim operation journal: %s", path)
	}
	if record.OperationID == "" {
		return claimJournalRecord{}, path, fmt.Errorf("invalid claim operation journal: %s", path)
	}
	if record.Holder == "" || record.TTLSeconds <= 0 {
		return claimJournalRecord{}, path, fmt.Errorf("incomplete claim operation journal: %s", path)
	}
	if record.OperatorOverride != (strings.TrimSpace(record.OverrideReason) != "") {
		return claimJournalRecord{}, path, fmt.Errorf("invalid claim override in operation journal: %s", path)
	}
	return record, path, nil
}

func claimRequestJournalPath(dir, target string) string {
	return filepath.Join(dir, fmt.Sprintf("claim-%s.json", sanitizeJournalName(target)))
}

// operationJournalDir is where dibs records an operation_id before sending
// the mutation it identifies.
//
// The failure this exists for is a lost response: the client sends a claim,
// the daemon commits it, and the reply never arrives (timeout, closed pipe,
// lost stdout). The operation_id is the only thing that can retrieve that
// committed outcome afterwards, so it must be durable BEFORE the request goes
// out — recording it only on success would lose it in exactly the case it is
// needed (AFC-SDD-0159 client persistence model).
const operationJournalDir = "~/.local/state/dibs/operations"
const legacyOperationJournalDir = "~/.local/state/af-coordinator/operations"

func expandOperationJournalDir() (string, error) {
	dir := operationJournalDir
	if home, err := os.UserHomeDir(); err == nil && config.Default().UsesLegacyDBPath() {
		legacy := filepath.Join(home, legacyOperationJournalDir[2:])
		if info, err := os.Stat(legacy); err == nil && info.IsDir() {
			dir = legacyOperationJournalDir
		}
	}
	if strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		dir = filepath.Join(home, dir[2:])
	}
	return dir, nil
}

// journalOperationID writes the operation ID for a pending mutation. It
// returns the file path and whatever the file held before, so a caller that
// learns the new operation definitively did not commit can put the previous
// key back — overwriting it unconditionally would discard the recovery key of
// an earlier operation whose outcome is still unknown.
//
// The directory is 0700 and the file 0600: an operation_id can replay a claim
// outcome that contains a lease token, so it is a capability and never
// world-readable.
func journalOperationID(kind, target, operationID string) (string, string, error) {
	dir, err := expandOperationJournalDir()
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create operation journal: %w", err)
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s.op", kind, sanitizeJournalName(target)))

	previous, _, err := readJournaledOperationID(kind, target)
	if err != nil {
		return "", "", err
	}

	// Write then fsync before the request is sent, so a crash between the
	// send and the reply cannot lose the key.
	if err := writeJournalFile(path, operationID); err != nil {
		return "", "", err
	}
	return path, previous, nil
}

func writeJournalFile(path, operationID string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("write operation journal: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(operationID + "\n"); err != nil {
		return fmt.Errorf("write operation journal: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync operation journal: %w", err)
	}
	return nil
}

// restoreJournaledOperationID puts back a previously journaled key after an
// attempt that the daemon definitively rejected. A rejected request never
// committed, so its key is worthless — while the key it displaced may still be
// the only way to recover a committed operation.
func restoreJournaledOperationID(path, previous string) {
	if previous == "" {
		_ = os.Remove(path)
		return
	}
	_ = writeJournalFile(path, previous)
}

// readJournaledOperationID returns a previously recorded operation ID, if any.
func readJournaledOperationID(kind, target string) (string, string, error) {
	dir, err := expandOperationJournalDir()
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s.op", kind, sanitizeJournalName(target)))
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", path, nil
	}
	if err != nil {
		return "", path, fmt.Errorf("read operation journal: %w", err)
	}
	return strings.TrimSpace(string(data)), path, nil
}

// sanitizeJournalName keeps a caller-supplied issue reference safe as a file
// name component; the journal path must not be steerable by its input.
func sanitizeJournalName(target string) string {
	var b strings.Builder
	for _, r := range target {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := b.String()
	if name == "" {
		return "unknown"
	}
	return name
}

// newOperationID generates the opaque idempotency key. UUIDv4 matches the
// repository's existing identifier convention and carries enough entropy that
// it cannot be guessed by an unrelated worker.
func newOperationID() string {
	return uuid.New().String()
}
