package ui

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/STR4NG3R/my-setup-arch/internal/engine"
)

type stepState int

const (
	pending stepState = iota
	running
	done
	failedSt
	skipped
)

type evMsg engine.Event

type runModel struct {
	title   string
	steps   []engine.Step
	state   []stepState
	notes   []string
	events  chan engine.Event
	cancel  context.CancelFunc
	spin    spinner.Model
	bar     progress.Model
	lines   []string
	w, h    int
	cur     int
	over    bool
	failed  []int
	logPath string
	doneMsg string

	chooser *extrasScreen // optional components, picked while the steps run
	choice  chan<- []string
	waiting bool // the pipeline reached the point where it needs the choice
}

// Run executes steps with a live progress view and returns the failed steps.
// doneMsg is shown when everything succeeded. With a Chooser, the optional
// components are picked on screen while the steps run.
func Run(ctx context.Context, env *engine.Env, title string, steps []engine.Step, logw io.Writer, logPath, doneMsg string, ch *Chooser) ([]engine.Step, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := &runModel{
		title: title, steps: steps, state: make([]stepState, len(steps)), notes: make([]string, len(steps)),
		events: make(chan engine.Event, 256), cancel: cancel, spin: spinner.New(spinner.WithSpinner(spinner.Dot)),
		bar: progress.New(progress.WithDefaultGradient(), progress.WithoutPercentage()), h: 24, w: 80,
		logPath: logPath, doneMsg: doneMsg,
	}
	if ch != nil {
		m.chooser, m.choice = newExtrasScreen(*ch), ch.Result
	}
	go func() {
		engine.Run(ctx, env, steps, func(ev engine.Event) {
			if ev.Kind == engine.EvLog && logw != nil {
				fmt.Fprintf(logw, "[%d] %s\n", ev.Index+1, ev.Line)
			}
			m.events <- ev
		})
		close(m.events)
	}()
	res, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	if err != nil {
		return nil, err
	}
	fm := res.(*runModel)
	out := make([]engine.Step, len(fm.failed))
	for i, f := range fm.failed {
		out[i] = fm.steps[f]
	}
	return out, nil
}

func (m *runModel) wait() tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-m.events
		if !ok {
			return evMsg{Kind: engine.EvFinish}
		}
		return evMsg(ev)
	}
}

func (m *runModel) Init() tea.Cmd { return tea.Batch(m.spin.Tick, m.wait()) }

func (m *runModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.bar.Width = max(msg.Width-10, 10)
	case spinner.TickMsg:
		var c tea.Cmd
		m.spin, c = m.spin.Update(msg)
		return m, c
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			m.cancel()
			if !m.over {
				m.over = true
				m.failed = append(m.failed, m.cur)
			}
			return m, tea.Quit
		case "q", "enter", "esc":
			if m.over {
				return m, tea.Quit
			}
		}
		if m.chooser != nil && !m.over {
			if m.chooser.update(msg) {
				m.choice <- m.chooser.ids()
				m.chooser = nil
			}
			return m, nil
		}
	case evMsg:
		switch msg.Kind {
		case engine.EvStart:
			m.cur = msg.Index
			m.state[msg.Index] = running
			m.waiting = m.steps[msg.Index].Expand != nil
		case engine.EvExpand:
			at := msg.Index + 1
			n := len(msg.Steps)
			m.steps = append(m.steps[:at], append(append([]engine.Step(nil), msg.Steps...), m.steps[at:]...)...)
			m.state = append(m.state[:at], append(make([]stepState, n), m.state[at:]...)...)
			m.notes = append(m.notes[:at], append(make([]string, n), m.notes[at:]...)...)
		case engine.EvLog:
			m.lines = append(m.lines, msg.Line)
			if len(m.lines) > 500 {
				m.lines = m.lines[len(m.lines)-500:]
			}
		case engine.EvDone:
			if msg.Err != nil {
				m.state[msg.Index] = failedSt
				m.notes[msg.Index] = msg.Err.Error()
				m.failed = append(m.failed, msg.Index)
			} else {
				m.state[msg.Index] = done
			}
		case engine.EvSkip:
			m.state[msg.Index] = skipped
			m.notes[msg.Index] = msg.Line
		case engine.EvFinish:
			m.over, m.chooser = true, nil
			return m, nil
		}
		return m, m.wait()
	}
	return m, nil
}

func (m *runModel) View() string {
	if m.chooser != nil && !m.over {
		return m.chooserView()
	}
	var b strings.Builder
	b.WriteString(header(m.title))
	n := 0
	for _, s := range m.state {
		if s == done || s == failedSt || s == skipped {
			n++
		}
	}
	b.WriteString(m.bar.ViewAs(float64(n)/float64(max(len(m.steps), 1))) + fmt.Sprintf(" %d/%d\n\n", n, len(m.steps)))

	// Step list, windowed around the running step to leave room for the log.
	listH := min(len(m.steps), max(m.h/2-3, 6))
	top := max(0, min(m.cur-listH/2, len(m.steps)-listH))
	for i := top; i < top+listH; i++ {
		icon, style := "○", dimStyle
		switch m.state[i] {
		case running:
			icon, style = m.spin.View(), curStyle
		case done:
			icon, style = "✓", okStyle
		case failedSt:
			icon, style = "✗", errStyle
		case skipped:
			icon, style = "–", dimStyle
		}
		line := icon + " " + m.steps[i].Title
		if m.notes[i] != "" {
			line += dimStyle.Render("  " + truncate(m.notes[i], max(m.w-len(m.steps[i].Title)-8, 10)))
		}
		b.WriteString(style.Render(line) + "\n")
	}

	var tail strings.Builder
	if m.over {
		tail.WriteString("\n")
		if len(m.failed) == 0 {
			tail.WriteString(okStyle.Render("✓ "+m.doneMsg) + "\n")
		} else {
			tail.WriteString(errStyle.Render(fmt.Sprintf("✗ %d step(s) failed:", len(m.failed))) + "\n")
			for _, i := range m.failed {
				tail.WriteString(errStyle.Render("  · "+m.steps[i].Title+": "+truncate(m.notes[i], m.w-len(m.steps[i].Title)-8)) + "\n")
			}
		}
		tail.WriteString(dimStyle.Render("Full log: "+m.logPath+"\nenter to exit") + "\n")
	}
	// Whatever is left after the fixed parts goes to the log tail.
	used := strings.Count(b.String(), "\n") + strings.Count(tail.String(), "\n") + 3
	logH := max(m.h-used, 0)
	b.WriteString("\n" + dimStyle.Render(strings.Repeat("─", max(min(m.w, 100), 10))) + "\n")
	start := max(0, len(m.lines)-logH)
	for _, l := range m.lines[start:] {
		b.WriteString(dimStyle.Render(truncate(l, m.w-1)) + "\n")
	}
	b.WriteString(tail.String())
	return strings.TrimRight(b.String(), "\n")
}

// chooserView shows the optional components menu with a compact status of
// the installation on top.
func (m *runModel) chooserView() string {
	var b strings.Builder
	b.WriteString(header(m.title))
	n := 0
	for _, s := range m.state {
		if s == done || s == failedSt || s == skipped {
			n++
		}
	}
	b.WriteString(m.bar.ViewAs(float64(n)/float64(max(len(m.steps), 1))) + fmt.Sprintf(" %d/%d\n", n, len(m.steps)))
	status := m.spin.View() + " " + m.steps[m.cur].Title
	if m.waiting {
		status = warnStyle.Render("● Base system ready: confirm your selection to continue")
	}
	b.WriteString(status + "\n")
	if len(m.lines) > 0 {
		b.WriteString(dimStyle.Render(truncate(m.lines[len(m.lines)-1], m.w-1)) + "\n")
	}
	b.WriteString("\n" + m.chooser.view(m.h-5))
	return b.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if n < 4 || len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
