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
// still updated and the transition still emitted (a missed alert is worse than
// a possible duplicate after restart); the caller logs the save error.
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
		_ = m.save(k, v) // ponytail: error is swallowed here; Task 10 wraps save to log it
		m.state[k] = v
		out = append(out, Transition{serverID, c, v})
	}
	return out
}
