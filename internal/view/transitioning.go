// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// All rights reserved.
//
// This software is confidential and proprietary information of ĀYŌDÈ.
// It is intended solely for internal use by authorized personnel within ĀYŌDÈ.
// Any unauthorized use, distribution, or reproduction of this software is strictly prohibited.
//
// https://ayode.institute

package view

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

// transitionWindow is how long a job stays on the board after its live link
// disappears.
//
// The run writer clears the live link the moment a step's agent answers and
// writes it again only when the next step launches (execution.go clearLive
// before the session stop, markLive at the next launch). Everything in between
// — the stop, the evidence check, the edge, the journal row, the next prompt
// and the launch — happens with the job in no index at all, so a board that
// reads only the indexes drops the row for that window.
const transitionWindow = 60 * time.Second

// transitioningState is what the state cell says while no live link exists.
const transitioningState = "transitioning..."

// rememberedLive is one job as it last looked while it had a live link.
type rememberedLive struct {
	at       time.Time
	leaf     *registry.Leaf
	instance render.Instance
}

// transitions remembers recently live jobs so a step boundary reads as a state
// change rather than as a disappearance.
type transitions struct {
	window time.Duration
	last   map[string]rememberedLive
}

func newTransitions(window time.Duration) *transitions {
	return &transitions{window: window, last: map[string]rememberedLive{}}
}

// apply adds a row for every job that was live within the window and is no
// longer in any index, with its state shown as transitioning. The leaf and the
// instance are carried over, so the record, log and model panes read exactly as
// they did while the job was live; nothing else about the row is altered.
func (t *transitions) apply(state liveState, now time.Time) liveState {
	if state.err != nil {
		// An unreadable registry is not an empty fleet: keep the previous rows
		// exactly as the caller already does, and do not age the memory out on a
		// read that told us nothing.
		return state
	}
	instances := state.document.Instances
	// scanLive appends the live links first, so the first Links entries are the
	// ones the live index admitted. Only those may become transitioning rows: a
	// job the board still lists as suspended or finished has its own row.
	liveCount := state.document.Links
	if liveCount < 0 || liveCount > len(instances) {
		liveCount = 0
	}
	live := make(map[string]struct{}, liveCount)
	for _, instance := range instances[:liveCount] {
		live[instance.Key] = struct{}{}
		t.last[instance.Key] = rememberedLive{
			at:       now,
			leaf:     state.leaves[instance.Key],
			instance: instance,
		}
	}
	present := make(map[string]struct{}, len(instances))
	for _, instance := range instances {
		present[instance.Key] = struct{}{}
	}
	// A job the board lists again keeps its own row; memory never shadows it.
	for key := range t.last {
		if _, seen := present[key]; !seen {
			continue
		}
		if _, stillLive := live[key]; !stillLive {
			delete(t.last, key)
		}
	}
	rows := make([]render.Instance, 0, len(t.last))
	for key, remembered := range t.last {
		if _, seen := present[key]; seen {
			continue
		}
		if now.Sub(remembered.at) > t.window {
			delete(t.last, key)
			continue
		}
		instance := remembered.instance
		instance.State = transitioningState
		rows = append(rows, instance)
		if state.instances == nil {
			state.instances = map[string]render.Instance{}
		}
		state.instances[key] = instance
		if remembered.leaf != nil {
			if state.leaves == nil {
				state.leaves = map[string]*registry.Leaf{}
			}
			state.leaves[key] = remembered.leaf
		}
	}
	if len(rows) == 0 {
		return state
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	ordered := make([]render.Instance, 0, len(instances)+len(rows))
	ordered = append(ordered, instances[:liveCount]...)
	ordered = append(ordered, rows...)
	ordered = append(ordered, instances[liveCount:]...)
	state.document.Instances = ordered
	return state
}

// transitionStorePath names the file that carries the memory between two
// single-shot console reads. The fleet's own storage root is used when it is
// known, so the memory sits beside the runs it describes; otherwise the reader's
// state directory, because a registry is never written to by a reader.
func transitionStorePath(root *registry.Root) string {
	if storage := strings.TrimSpace(root.StorageRoot()); storage != "" {
		return filepath.Join(storage, "oribi", "transitions.json")
	}
	if base := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); base != "" {
		return filepath.Join(base, "oribi", "transitions.json")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "state", "oribi", "transitions.json")
	}
	return ""
}

// storedTransition is one remembered job as JSON: the row it had while it was
// live. The leaf is not stored, because a single-shot console read has no panes
// to fill and a reader must not cache another reader's tree.
type storedTransition struct {
	Key      string `json:"key"`
	Issue    string `json:"issue,omitempty"`
	Agent    string `json:"agent,omitempty"`
	Step     string `json:"step,omitempty"`
	Instance string `json:"instance,omitempty"`
	State    string `json:"state,omitempty"`
	Verdict  string `json:"verdict"`
	SeenAt   string `json:"seenAt"`
}

type transitionFile struct {
	Version int                `json:"version"`
	Rows    []storedTransition `json:"rows"`
}

// loadTransitions seeds the memory from the store, so a console read minutes
// after the last one still knows which jobs were live a moment ago.
func loadTransitions(path string, window time.Duration, now time.Time) *transitions {
	memory := newTransitions(window)
	if path == "" {
		return memory
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return memory
	}
	var file transitionFile
	if err := json.Unmarshal(data, &file); err != nil {
		return memory
	}
	for _, row := range file.Rows {
		seen, err := time.Parse(time.RFC3339Nano, row.SeenAt)
		if err != nil || now.Sub(seen) > window {
			continue
		}
		memory.last[row.Key] = rememberedLive{
			at: seen,
			instance: render.Instance{
				Key: row.Key, Issue: row.Issue, Agent: row.Agent, Step: row.Step,
				Instance: row.Instance, State: row.State, Verdict: row.Verdict,
			},
		}
	}
	return memory
}

// save writes the memory back. A store that cannot be written is not a reason to
// fail a board read: the next read simply starts without it.
func (t *transitions) save(path string) {
	if path == "" {
		return
	}
	rows := make([]storedTransition, 0, len(t.last))
	for key, remembered := range t.last {
		rows = append(rows, storedTransition{
			Key: key, Issue: remembered.instance.Issue, Agent: remembered.instance.Agent,
			Step: remembered.instance.Step, Instance: remembered.instance.Instance,
			State: remembered.instance.State, Verdict: remembered.instance.Verdict,
			SeenAt: remembered.at.UTC().Format(time.RFC3339Nano),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key < rows[j].Key })
	data, err := json.Marshal(transitionFile{Version: 1, Rows: rows})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, append(data, '\n'), 0o600)
}
