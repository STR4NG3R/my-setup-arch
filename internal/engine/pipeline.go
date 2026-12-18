package engine

import (
	"context"
)

// Step is one unit of work shown in the UI.
type Step struct {
	ID       string
	Title    string
	Desc     string
	Default  bool // pre-selected in the menu
	Critical bool // a failure aborts the rest of the run
	// Skip returns a non-empty reason when the step does not apply.
	Skip func(*Env) string
	Run  func(context.Context, *Env) error
	// Expand, when set instead of Run, returns steps to insert right after
	// this one. It may block (for example until the user picks the optional
	// components), so the steps before it keep running in the meantime.
	Expand func(context.Context, *Env) ([]Step, error)
}

// EventKind identifies a pipeline event.
type EventKind int

const (
	EvStart EventKind = iota
	EvLog
	EvDone
	EvSkip
	EvFinish
	// EvExpand: Steps were inserted after Index; later indexes include them.
	EvExpand
)

// Event is emitted by Run.
type Event struct {
	Kind  EventKind
	Index int
	Line  string
	Err   error
	Steps []Step // EvExpand only
}

// Run executes steps in order and reports progress through emit. It returns
// the steps that failed.
func Run(ctx context.Context, env *Env, steps []Step, emit func(Event)) (failed []Step) {
	steps = append([]Step(nil), steps...)
	cur := 0
	env.Log = func(s string) { emit(Event{Kind: EvLog, Index: cur, Line: s}) }
	defer func() { emit(Event{Kind: EvFinish, Index: len(steps)}) }()

	for i := 0; i < len(steps); i++ {
		st := steps[i]
		cur = i
		if ctx.Err() != nil {
			return failed
		}
		if st.Skip != nil {
			if why := st.Skip(env); why != "" {
				emit(Event{Kind: EvSkip, Index: i, Line: why})
				continue
			}
		}
		emit(Event{Kind: EvStart, Index: i})
		var err error
		if st.Expand != nil {
			var more []Step
			if more, err = st.Expand(ctx, env); err == nil && len(more) > 0 {
				steps = append(steps[:i+1], append(append([]Step(nil), more...), steps[i+1:]...)...)
				emit(Event{Kind: EvExpand, Index: i, Steps: more})
			}
		} else if st.Run != nil {
			err = st.Run(ctx, env)
		}
		emit(Event{Kind: EvDone, Index: i, Err: err})
		if err != nil {
			failed = append(failed, st)
			if st.Critical {
				return failed
			}
		}
	}
	return failed
}
