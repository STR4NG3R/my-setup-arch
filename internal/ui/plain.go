package ui

import (
	"context"
	"fmt"
	"io"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
)

// RunPlain executes steps printing progress to w (no TTY needed). It returns
// the failed steps.
func RunPlain(ctx context.Context, env *engine.Env, steps []engine.Step, w, logw io.Writer) []engine.Step {
	steps = append([]engine.Step(nil), steps...)
	return engine.Run(ctx, env, steps, func(ev engine.Event) {
		switch ev.Kind {
		case engine.EvExpand:
			at := ev.Index + 1
			steps = append(steps[:at], append(append([]engine.Step(nil), ev.Steps...), steps[at:]...)...)
		case engine.EvStart:
			fmt.Fprintf(w, "\n==> [%d/%d] %s\n", ev.Index+1, len(steps), steps[ev.Index].Title)
		case engine.EvSkip:
			fmt.Fprintf(w, "--> [%d/%d] %s: skipped (%s)\n", ev.Index+1, len(steps), steps[ev.Index].Title, ev.Line)
		case engine.EvLog:
			fmt.Fprintln(w, "    "+ev.Line)
			if logw != nil {
				fmt.Fprintf(logw, "[%d] %s\n", ev.Index+1, ev.Line)
			}
		case engine.EvDone:
			if ev.Err != nil {
				fmt.Fprintf(w, "!!! %s: %v\n", steps[ev.Index].Title, ev.Err)
			}
		}
	})
}
