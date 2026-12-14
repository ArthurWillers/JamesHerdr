package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const currentIdempotencyVersion = 1

type IdempotencyEntry struct {
	RequestID string          `json:"requestId"`
	Command   string          `json:"command"`
	ArgsHash  string          `json:"argsHash"`
	Status    string          `json:"status"` // pending | completed
	Result    json.RawMessage `json:"result,omitempty"`
	CreatedAt int64           `json:"createdAt"`
	UpdatedAt int64           `json:"updatedAt"`
}

type IdempotencyLedger struct {
	Version int                         `json:"version"`
	Entries map[string]IdempotencyEntry `json:"entries"`
}

type IdempotencyConflictError struct {
	RequestID string
	Command   string
	Message   string
}

func (e *IdempotencyConflictError) Error() string {
	return e.Message
}

type IdempotencyInProgressError struct {
	RequestID string
	Command   string
}

func (e *IdempotencyInProgressError) Error() string {
	return fmt.Sprintf("request-id %q for %s is already in progress", e.RequestID, e.Command)
}

type IdempotencyClaim struct {
	Duplicate bool
	Entry     IdempotencyEntry
}

func idempotencyFile() string {
	return filepath.Join(dataDir(), "idempotency.json")
}

func hashCanonicalArgs(command string, args map[string]any) string {
	payload := map[string]any{
		"command": command,
		"args":    args,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func loadIdempotencyUnlocked() IdempotencyLedger {
	ensureDirs()
	raw, err := os.ReadFile(idempotencyFile())
	if err != nil {
		return IdempotencyLedger{Version: currentIdempotencyVersion, Entries: map[string]IdempotencyEntry{}}
	}
	var ledger IdempotencyLedger
	if err := json.Unmarshal(raw, &ledger); err != nil || ledger.Version < 0 {
		return IdempotencyLedger{Version: currentIdempotencyVersion, Entries: map[string]IdempotencyEntry{}}
	}
	if ledger.Version == 0 {
		ledger.Version = currentIdempotencyVersion
	}
	if ledger.Entries == nil {
		ledger.Entries = map[string]IdempotencyEntry{}
	}
	return ledger
}

func saveIdempotencyUnlocked(ledger IdempotencyLedger) error {
	ensureDirs()
	if ledger.Version < currentIdempotencyVersion {
		ledger.Version = currentIdempotencyVersion
	}
	if ledger.Entries == nil {
		ledger.Entries = map[string]IdempotencyEntry{}
	}
	b, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicMode(idempotencyFile(), append(b, '\n'), 0o600)
}

// claimIdempotency atomically claims requestID before any side effect runs.
// - If unseen: writes a "pending" entry and returns Duplicate=false.
// - If seen with same command+args and completed: returns Duplicate=true with stored result.
// - If seen with different command or args: returns *IdempotencyConflictError (non-retryable).
// - If seen with same command+args and still pending: returns *IdempotencyInProgressError.
func claimIdempotency(requestID, command string, args map[string]any) (*IdempotencyClaim, error) {
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return &IdempotencyClaim{Duplicate: false}, nil
	}
	argsHash := hashCanonicalArgs(command, args)
	var claim IdempotencyClaim
	err := withFileLock(idempotencyFile()+".lock", func() error {
		ledger := loadIdempotencyUnlocked()
		if existing, ok := ledger.Entries[reqID]; ok {
			if existing.Command != command || existing.ArgsHash != argsHash {
				return &IdempotencyConflictError{
					RequestID: reqID,
					Command:   command,
					Message:   fmt.Sprintf("request-id %q was already used with different command or arguments (existing command: %s)", reqID, existing.Command),
				}
			}
			if existing.Status == "completed" {
				claim = IdempotencyClaim{Duplicate: true, Entry: existing}
				return nil
			}
			return &IdempotencyInProgressError{RequestID: reqID, Command: command}
		}
		now := time.Now().UnixMilli()
		entry := IdempotencyEntry{
			RequestID: reqID,
			Command:   command,
			ArgsHash:  argsHash,
			Status:    "pending",
			CreatedAt: now,
			UpdatedAt: now,
		}
		ledger.Entries[reqID] = entry
		if err := saveIdempotencyUnlocked(ledger); err != nil {
			return err
		}
		claim = IdempotencyClaim{Duplicate: false, Entry: entry}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &claim, nil
}

func completeIdempotency(requestID string, result any) error {
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return withFileLock(idempotencyFile()+".lock", func() error {
		ledger := loadIdempotencyUnlocked()
		entry, ok := ledger.Entries[reqID]
		if !ok {
			return nil
		}
		entry.Status = "completed"
		entry.Result = raw
		entry.UpdatedAt = time.Now().UnixMilli()
		ledger.Entries[reqID] = entry
		return saveIdempotencyUnlocked(ledger)
	})
}

func releaseIdempotency(requestID string) error {
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return nil
	}
	return withFileLock(idempotencyFile()+".lock", func() error {
		ledger := loadIdempotencyUnlocked()
		if entry, ok := ledger.Entries[reqID]; ok && entry.Status == "pending" {
			delete(ledger.Entries, reqID)
			return saveIdempotencyUnlocked(ledger)
		}
		return nil
	})
}

// duplicateResultWithFlag decodes the stored JSON object and injects "duplicate": true.
func duplicateResultWithFlag(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
	}
	m["duplicate"] = true
	return m
}

func handleIdempotencyClaimErr(err error) int {
	var conflict *IdempotencyConflictError
	if errors.As(err, &conflict) {
		return outErrRetryable("idempotency_conflict", conflict.Error(), false)
	}
	var inProg *IdempotencyInProgressError
	if errors.As(err, &inProg) {
		return outErrRetryable("idempotency_in_progress", inProg.Error(), true)
	}
	return outErr("idempotency_failed", err.Error())
}
