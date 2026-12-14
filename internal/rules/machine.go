package rules

import "github.com/2junhee07/Server_Management/internal/store"

type Transition struct {
	ServerID int64
	Cond     Cond
	Entered  bool
}

// Machine fires each alert once on entry and once on recovery.
// Not goroutine-safe: the manager calls it from its single 1s tick goroutine.
type Machine struct {
	state map[store.AlertKey]bool
	save  func(store.AlertKey, bool) error
}

func NewMachine(initial map[store.AlertKey]bool, save func(store.AlertKey, bool) error) *Machine {
	s := make(map[store.AlertKey]bool, len(initial))
	for k, v := range initial {
		s[k] = v
	}
	return &Machine{state: s, save: save}
}

// Step compares only the keys present in conds. If save fails the state is
// kept, so the next Step retries: no alert lost, none duplicated.
func (m *Machine) Step(serverID int64, conds map[Cond]bool) []Transition {
	var out []Transition
	for _, c := range condOrder {
		v, ok := conds[c]
		if !ok {
			continue
		}
		k := store.AlertKey{ServerID: serverID, Cond: string(c)}
		if m.state[k] == v {
			continue
		}
		if err := m.save(k, v); err != nil {
			continue
		}
		m.state[k] = v
		out = append(out, Transition{serverID, c, v})
	}
	return out
}
