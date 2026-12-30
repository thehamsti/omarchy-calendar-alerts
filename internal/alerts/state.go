package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/thehamsti/omarchy-calendar-alerts/internal/model"
)

const (
	stateFileName = "state.json"
	stateMaxAge   = 48 * time.Hour
	healthMaxAge  = 7 * 24 * time.Hour
)

type State struct {
	Fired          map[string]time.Time            `json:"fired"`
	Snoozed        map[string]time.Time            `json:"snoozed"`
	Dismissed      map[string]time.Time            `json:"dismissed"`
	CalendarHealth map[string]*CalendarHealthState `json:"calendarHealth,omitempty"`
	LastSnapshot   *model.Snapshot                 `json:"lastSnapshot,omitempty"`
}

func newState() *State {
	return &State{
		Fired:          make(map[string]time.Time),
		Snoozed:        make(map[string]time.Time),
		Dismissed:      make(map[string]time.Time),
		CalendarHealth: make(map[string]*CalendarHealthState),
	}
}

func ensureMaps(st *State) {
	if st.Fired == nil {
		st.Fired = make(map[string]time.Time)
	}
	if st.Snoozed == nil {
		st.Snoozed = make(map[string]time.Time)
	}
	if st.Dismissed == nil {
		st.Dismissed = make(map[string]time.Time)
	}
	if st.CalendarHealth == nil {
		st.CalendarHealth = make(map[string]*CalendarHealthState)
	}
}

type CorruptStateError struct {
	Path string
	Err  error
}

func (e *CorruptStateError) Error() string {
	return fmt.Sprintf("parse state %s: %v", e.Path, e.Err)
}

func (e *CorruptStateError) Unwrap() error {
	return e.Err
}

func LoadState(stateDir string) (*State, error) {
	path := filepath.Join(stateDir, stateFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return newState(), nil
		}
		return nil, fmt.Errorf("read state %s: %w", path, err)
	}

	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		_ = os.Rename(path, path+".corrupt")
		return newState(), &CorruptStateError{Path: path, Err: err}
	}
	ensureMaps(&st)
	return &st, nil
}

func SaveState(stateDir string, st *State) error {
	if st == nil {
		st = newState()
	}
	ensureMaps(st)
	pruneState(st, time.Now())

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("create state dir %s: %w", stateDir, err)
	}

	data, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}

	tmp, err := os.CreateTemp(stateDir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp state file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync temp state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp state file: %w", err)
	}

	finalPath := filepath.Join(stateDir, stateFileName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		return fmt.Errorf("replace state file %s: %w", finalPath, err)
	}
	return nil
}

func pruneState(st *State, now time.Time) {
	cutoff := now.Add(-stateMaxAge)
	for k, ts := range st.Fired {
		if ts.Before(cutoff) {
			delete(st.Fired, k)
		}
	}
	for k, ts := range st.Snoozed {
		if ts.Before(cutoff) {
			delete(st.Snoozed, k)
		}
	}
	for k, ts := range st.Dismissed {
		if ts.Before(cutoff) {
			delete(st.Dismissed, k)
		}
	}
	healthCutoff := now.Add(-healthMaxAge)
	for calID, h := range st.CalendarHealth {
		if h == nil {
			delete(st.CalendarHealth, calID)
			continue
		}
		healthy := h.ConsecutiveFailures == 0 && h.LastErrorKind == "" && !h.NotifiedOutage && !h.BackoffUntil.After(now)
		if !healthy {
			continue
		}
		last := h.LastSyncedAt
		if h.LastNotifiedAt.After(last) {
			last = h.LastNotifiedAt
		}
		if !last.IsZero() && last.Before(healthCutoff) {
			delete(st.CalendarHealth, calID)
		}
	}
}

func ApplyUserState(events []model.Event, st *State, now time.Time) []model.Event {
	out := make([]model.Event, len(events))
	copy(out, events)
	if st == nil {
		return out
	}

	for i := range out {
		ev := &out[i]
		if until, ok := st.Snoozed[ev.ID]; ok && until.After(now) {
			u := until
			ev.SnoozedUntil = &u
		} else {
			ev.SnoozedUntil = nil
		}
		if _, ok := st.Dismissed[ev.ID]; ok {
			ev.Dismissed = true
		}
	}
	return out
}

func SnoozeEvent(st *State, eventID string, until time.Time) {
	ensureMaps(st)
	st.Snoozed[eventID] = until
	delete(st.Dismissed, eventID)
}

func DismissEvent(st *State, eventID string, now time.Time) {
	ensureMaps(st)
	st.Dismissed[eventID] = now
	delete(st.Snoozed, eventID)
}

func firedKey(eventID, stageKey string) string {
	return eventID + ":" + stageKey
}
