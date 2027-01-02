package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

const codexCheckpointExt = ".codex-checkpoint"

// ErrNoCheckpoint means the hook asked for no recap that matches the call.
var ErrNoCheckpoint = errors.New("no pending checkpoint for this session, turn and project")

type codexCheckpoint struct {
	Count     int    `json:"count"`
	Requested int    `json:"requested"`
	Project   string `json:"project"`
	TurnID    string `json:"turn_id"`
}

func (c codexCheckpoint) due() bool {
	return c.Count >= IntakeThreshold && c.Count > c.Requested
}

// CodexCheckpointDue lets Stop avoid opening the memory store on ordinary turns.
func CodexCheckpointDue(sessionID string) bool {
	checkpoint, err := readCodexCheckpoint(sessionID)
	return err == nil && checkpoint.due()
}

// CountCodexChange records one native patch invocation.
func CountCodexChange(sessionID string) error {
	return updateCodexCheckpoint(sessionID, func(checkpoint *codexCheckpoint) (bool, error) {
		checkpoint.Count++
		return true, nil
	})
}

// RequestCodexCheckpoint records the edits offered to this turn. New edits can
// trigger another request if the recap never arrived.
func RequestCodexCheckpoint(sessionID, turnID, project string) (bool, error) {
	if _, err := safeID(turnID); err != nil {
		return false, err
	}
	var requested bool
	err := updateCodexCheckpoint(sessionID, func(checkpoint *codexCheckpoint) (bool, error) {
		if project == "" || !checkpoint.due() || checkpoint.TurnID == turnID {
			return false, nil
		}
		checkpoint.Requested = checkpoint.Count
		checkpoint.TurnID = turnID
		checkpoint.Project = project
		requested = true
		return true, nil
	})
	return requested && err == nil, err
}

// CompleteCodexCheckpoint acknowledges exactly the edits offered to a matching
// session, turn and project, after the recap has been saved or declined.
func CompleteCodexCheckpoint(sessionID, turnID, project string, complete func() error) error {
	return updateCodexCheckpoint(sessionID, func(checkpoint *codexCheckpoint) (bool, error) {
		if project == "" || checkpoint.Requested == 0 || checkpoint.TurnID != turnID || checkpoint.Project != project {
			return false, ErrNoCheckpoint
		}
		if err := complete(); err != nil {
			return false, err
		}
		*checkpoint = codexCheckpoint{Count: checkpoint.Count - checkpoint.Requested, TurnID: turnID}
		return true, nil
	})
}

func readCodexCheckpoint(sessionID string) (codexCheckpoint, error) {
	var checkpoint codexCheckpoint
	path, err := sessionPath(sessionID, codexCheckpointExt)
	if err != nil {
		return checkpoint, err
	}
	data, err := os.ReadFile(path) // #nosec G304 -- path uses a validated session ID.
	if os.IsNotExist(err) {
		checkpoint.Count, err = ChangeCount(sessionID) // Adopt a tally from the previous Codex hook.
		return checkpoint, err
	}
	if err != nil {
		return checkpoint, err
	}
	err = json.Unmarshal(data, &checkpoint)
	return checkpoint, err
}

func updateCodexCheckpoint(sessionID string, update func(*codexCheckpoint) (bool, error)) error {
	path, err := sessionPath(sessionID, codexCheckpointExt)
	if err != nil {
		return err
	}
	if err := ensureSessionsDir(); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path)) // #nosec G304 -- fixed sessions directory.
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	// The kernel releases the lock on close, including on process exit.
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	checkpoint, err := readCodexCheckpoint(sessionID)
	if err != nil {
		return err
	}
	changed, err := update(&checkpoint)
	if err != nil || !changed {
		return err
	}
	tmp, err := os.CreateTemp(dir.Name(), ".codex-checkpoint-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = json.NewEncoder(tmp).Encode(checkpoint)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
