package ui

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// Navigation messages understood by the wizard.
type (
	nextMsg struct{}
	backMsg struct{}
	jumpMsg struct{ id string }
)

func next() tea.Msg { return nextMsg{} }

// screen is one page of the wizard.
type screen interface {
	Init() tea.Cmd
	Update(tea.Msg) (screen, tea.Cmd)
	View() string
}

// ── picker ────────────────────────────────────────────────

type item struct {
	Label, Value, Desc string
	Disabled           bool
	Data               int // free-form payload (e.g. a disk size in MiB)
}

type loadedMsg struct {
	id    *pickerScreen
	items []item
	err   error
}

type pickerScreen struct {
	title, hint string
	items       []item
	view        []int
	filter      textinput.Model
	filterable  bool
	cursor, top int
	pageH       int
	loader      func() ([]item, error)
	loading     bool
	err         error
	spin        spinner.Model
	initial     string
	onPick      func(item) tea.Cmd

	// Optional side panel (the keyboard preview): it follows the highlighted
	// item and, after Tab, receives the keys. Tab switches back to the list.
	panel     panel
	testFocus bool
	lastSeen  string
	width     int
}

// typingPanel is a panel that takes keys after Tab (the keyboard preview).
type typingPanel interface{ Typing() bool }

func (p *pickerScreen) typing() bool {
	t, ok := p.panel.(typingPanel)
	return ok && t.Typing()
}

// panel is an area shown under a picker's list.
type panel interface {
	Cursor(it item) tea.Cmd   // the highlighted item changed
	Key(k tea.KeyMsg) tea.Cmd // a key arrived while the panel has the focus
	Msg(m tea.Msg) tea.Cmd    // any other message (results of its commands)
	View(focused bool, width int) string
	// Height says how many lines the panel takes in a terminal of termH
	// rows; panels shrink (or hide parts) on small consoles.
	Height(termH int) int
}

// cyclingPanel is a panel with options of its own, changed with ←/→ (the
// keyboard variants).
type cyclingPanel interface{ Cycle(dir int) }

func newPicker(title, hint string, items []item, onPick func(item) tea.Cmd) *pickerScreen {
	ti := textinput.New()
	ti.Prompt = "Search: "
	ti.Focus()
	p := &pickerScreen{title: title, hint: hint, items: items, filter: ti, pageH: 12, onPick: onPick,
		spin: spinner.New(spinner.WithSpinner(spinner.Dot)), filterable: len(items) > 12}
	p.refilter()
	return p
}

func newLoadingPicker(title, hint, initial string, loader func() ([]item, error), onPick func(item) tea.Cmd) *pickerScreen {
	p := newPicker(title, hint, nil, onPick)
	p.loader, p.loading, p.initial, p.filterable = loader, true, initial, true
	return p
}

// withPanel attaches a panel to the picker.
func (p *pickerScreen) withPanel(pn panel) *pickerScreen {
	p.panel = pn
	return p
}

// current returns the highlighted item.
func (p *pickerScreen) current() (item, bool) {
	if p.cursor < 0 || p.cursor >= len(p.view) {
		return item{}, false
	}
	return p.items[p.view[p.cursor]], true
}

// previewCmd tells the panel when the highlighted item changed.
func (p *pickerScreen) previewCmd() tea.Cmd {
	if p.panel == nil {
		return nil
	}
	it, ok := p.current()
	if !ok || it.Value == p.lastSeen {
		return nil
	}
	p.lastSeen = it.Value
	return p.panel.Cursor(it)
}

func (p *pickerScreen) setFocus(test bool) {
	p.testFocus = test
	if test {
		p.filter.Blur()
	} else {
		p.filter.Focus()
	}
}

func (p *pickerScreen) Init() tea.Cmd {
	if p.loader == nil {
		return p.previewCmd() // show the panel for the initially highlighted item
	}
	return tea.Batch(p.spin.Tick, func() tea.Msg {
		it, err := p.loader()
		return loadedMsg{id: p, items: it, err: err}
	})
}

func (p *pickerScreen) refilter() {
	words := strings.Fields(strings.ToLower(p.filter.Value()))
	p.view = p.view[:0]
	for i, it := range p.items {
		h := strings.ToLower(it.Label + " " + it.Value)
		ok := true
		for _, w := range words {
			if !strings.Contains(h, w) {
				ok = false
				break
			}
		}
		if ok {
			p.view = append(p.view, i)
		}
	}
	p.cursor, p.top = 0, 0
}

func (p *pickerScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg.(type) {
	case loadedMsg, spinner.TickMsg, tea.WindowSizeMsg, tea.KeyMsg:
	default:
		if p.panel != nil {
			return p, p.panel.Msg(msg)
		}
	}
	switch msg := msg.(type) {
	case loadedMsg:
		if msg.id != p {
			return p, nil
		}
		p.loading, p.items, p.err = false, msg.items, msg.err
		p.filterable = len(p.items) > 12
		p.refilter()
		for vi, ii := range p.view {
			if p.initial != "" && p.items[ii].Value == p.initial {
				p.cursor = vi
				p.top = max(0, vi-p.pageH/2)
			}
		}
		return p, p.previewCmd()
	case spinner.TickMsg:
		if !p.loading {
			return p, nil
		}
		var c tea.Cmd
		p.spin, c = p.spin.Update(msg)
		return p, c
	case tea.WindowSizeMsg:
		overhead := 13 // header, hint, search, description box, footer, spacing
		if p.panel != nil {
			overhead += p.panel.Height(msg.Height)
		}
		p.pageH = max(msg.Height-overhead, 4)
		p.width = msg.Width
	case tea.KeyMsg:
		if p.loading {
			return p, nil
		}
		if p.panel != nil && p.testFocus && msg.String() != "tab" && msg.String() != "enter" {
			return p, p.panel.Key(msg)
		}
		if c, ok := p.panel.(cyclingPanel); ok && (msg.String() == "left" || msg.String() == "right") {
			c.Cycle(map[string]int{"left": -1, "right": 1}[msg.String()])
			return p, nil
		}
		switch msg.String() {
		case "tab":
			if p.panel != nil && p.typing() {
				p.setFocus(!p.testFocus)
				return p, nil
			}
		case "up":
			p.cursor = max(p.cursor-1, 0)
		case "down":
			p.cursor = min(p.cursor+1, len(p.view)-1)
		case "pgup":
			p.cursor = max(p.cursor-p.pageH, 0)
		case "pgdown":
			p.cursor = min(p.cursor+p.pageH, len(p.view)-1)
		case "enter":
			if len(p.view) > 0 {
				it := p.items[p.view[p.cursor]]
				if !it.Disabled {
					return p, p.onPick(it)
				}
			}
			return p, nil
		default:
			if p.filterable {
				var c tea.Cmd
				p.filter, c = p.filter.Update(msg)
				p.refilter()
				return p, tea.Batch(c, p.previewCmd())
			}
		}
		if p.cursor < p.top {
			p.top = p.cursor
		}
		if p.cursor >= p.top+p.pageH {
			p.top = p.cursor - p.pageH + 1
		}
		return p, p.previewCmd()
	}
	return p, nil
}

func (p *pickerScreen) View() string {
	var b strings.Builder
	b.WriteString(header(p.title))
	if p.hint != "" {
		b.WriteString(dimStyle.Render(p.hint) + "\n")
	}
	b.WriteString("\n")
	switch {
	case p.loading:
		b.WriteString(p.spin.View() + " Loading…\n")
	case p.err != nil:
		b.WriteString(errStyle.Render("Error: "+p.err.Error()) + "\n")
	default:
		if p.filterable {
			b.WriteString(p.filter.View() + "\n\n")
		}
		end := min(p.top+p.pageH, len(p.view))
		for vi := p.top; vi < end; vi++ {
			it := p.items[p.view[vi]]
			line := it.Label
			switch {
			case it.Disabled:
				line = dimStyle.Render("  " + line)
			case vi == p.cursor:
				line = curStyle.Render("› " + line)
			default:
				line = "  " + line
			}
			b.WriteString(line + "\n")
		}
		if len(p.view) == 0 {
			b.WriteString(dimStyle.Render("  no results") + "\n")
		} else if d := p.items[p.view[p.cursor]].Desc; d != "" {
			b.WriteString("\n" + boxStyle.Render(d) + "\n")
		}
	}
	if p.panel != nil && !p.loading && p.err == nil {
		b.WriteString("\n" + p.panel.View(p.testFocus, p.width) + "\n")
	}
	foot := "↑/↓ move · enter select · esc back · ctrl+c quit"
	if p.panel != nil && p.typing() {
		foot = "↑/↓ layout · ←/→ variant · tab type to test · enter select · esc back"
	}
	b.WriteString("\n" + dimStyle.Render(foot))
	return b.String()
}

// ── text input ────────────────────────────────────────────

type inputScreen struct {
	title, prompt, hint string
	in                  textinput.Model
	validate            func(string) error
	onSubmit            func(string) tea.Cmd
	err                 error
}

func newInput(title, prompt, hint, initial string, mask bool, validate func(string) error, onSubmit func(string) tea.Cmd) *inputScreen {
	ti := textinput.New()
	ti.Prompt = prompt + " "
	ti.SetValue(initial)
	ti.CharLimit = 128
	if mask {
		ti.EchoMode = textinput.EchoPassword
		ti.EchoCharacter = '•'
	}
	ti.Focus()
	return &inputScreen{title: title, prompt: prompt, hint: hint, in: ti, validate: validate, onSubmit: onSubmit}
}

func (s *inputScreen) Init() tea.Cmd { return textinput.Blink }

func (s *inputScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "enter" {
		v := s.in.Value()
		if s.validate != nil {
			if err := s.validate(v); err != nil {
				s.err = err
				return s, nil
			}
		}
		return s, s.onSubmit(v)
	}
	var c tea.Cmd
	s.in, c = s.in.Update(msg)
	if _, ok := msg.(tea.KeyMsg); ok {
		s.err = nil // only typing clears the message, not cursor blinks
	}
	return s, c
}

func (s *inputScreen) View() string {
	out := header(s.title)
	if s.hint != "" {
		out += dimStyle.Render(s.hint) + "\n"
	}
	out += "\n" + s.in.View() + "\n"
	if s.err != nil {
		out += "\n" + errStyle.Render(s.err.Error()) + "\n"
	}
	return out + "\n" + dimStyle.Render("enter accept · esc back · ctrl+c quit")
}

// ── message ───────────────────────────────────────────────

type messageScreen struct {
	title, body string
	onEnter     func() tea.Cmd
}

func (m *messageScreen) Init() tea.Cmd { return nil }
func (m *messageScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "enter" {
		return m, m.onEnter()
	}
	return m, nil
}
func (m *messageScreen) View() string {
	return header(m.title) + "\n" + m.body + "\n\n" + dimStyle.Render("enter continue · esc back · ctrl+c quit")
}

// ── background task ───────────────────────────────────────

type taskDoneMsg struct {
	id  *taskScreen
	err error
}

type taskScreen struct {
	title, label string
	run          func() error
	onDone       func(err error) tea.Cmd
	spin         spinner.Model
	finished     bool
	err          error
}

func (t *taskScreen) Init() tea.Cmd {
	t.spin = spinner.New(spinner.WithSpinner(spinner.Dot))
	return tea.Batch(t.spin.Tick, func() tea.Msg { return taskDoneMsg{id: t, err: t.run()} })
}

func (t *taskScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case taskDoneMsg:
		if msg.id != t {
			return t, nil
		}
		t.finished, t.err = true, msg.err
		if t.err == nil {
			return t, t.onDone(nil)
		}
	case spinner.TickMsg:
		if t.finished {
			return t, nil
		}
		var c tea.Cmd
		t.spin, c = t.spin.Update(msg)
		return t, c
	case tea.KeyMsg:
		if t.finished && t.err != nil && msg.String() == "enter" {
			return t, t.onDone(t.err)
		}
	}
	return t, nil
}

func (t *taskScreen) View() string {
	if t.finished && t.err != nil {
		return header(t.title) + "\n" + errStyle.Render(t.err.Error()) + "\n\n" + dimStyle.Render("enter to retry · esc back")
	}
	return header(t.title) + "\n" + t.spin.View() + " " + t.label + "\n"
}

// ── external program (cfdisk) ─────────────────────────────

type execScreen struct {
	title string
	cmd   *exec.Cmd
}

type execDoneMsg struct{ err error }

func (e *execScreen) Init() tea.Cmd {
	return tea.ExecProcess(e.cmd, func(err error) tea.Msg { return execDoneMsg{err} })
}
func (e *execScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	if _, ok := msg.(execDoneMsg); ok {
		return e, next
	}
	return e, nil
}
func (e *execScreen) View() string {
	return header(e.title) + "\nOpening " + strings.Join(e.cmd.Args, " ") + "…\n"
}

// ── typed confirmation ────────────────────────────────────

type confirmScreen struct {
	title, summary, expect string
	prompt                 string // overrides the default warning; %q is the phrase to type
	in                     textinput.Model
	onOK                   func() tea.Cmd
	err                    error
}

func newConfirm(title, summary, expect string, onOK func() tea.Cmd) *confirmScreen {
	ti := textinput.New()
	ti.Prompt = "> "
	ti.Focus()
	return &confirmScreen{title: title, summary: summary, expect: expect, in: ti, onOK: onOK}
}

func (c *confirmScreen) Init() tea.Cmd { return textinput.Blink }
func (c *confirmScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok && k.String() == "enter" {
		if strings.TrimSpace(c.in.Value()) == c.expect {
			return c, c.onOK()
		}
		c.err = errors.New("does not match: nothing was touched")
		return c, nil
	}
	var cmd tea.Cmd
	c.in, cmd = c.in.Update(msg)
	if _, ok := msg.(tea.KeyMsg); ok {
		c.err = nil
	}
	return c, cmd
}
func (c *confirmScreen) View() string {
	prompt := c.prompt
	if prompt == "" {
		prompt = "This is destructive. Type %q to continue:"
	}
	out := header(c.title) + "\n" + c.summary + "\n\n" +
		warnStyle.Render(fmt.Sprintf(prompt, c.expect)) + "\n" + c.in.View() + "\n"
	if c.err != nil {
		out += errStyle.Render(c.err.Error()) + "\n"
	}
	return out + "\n" + dimStyle.Render("enter confirm · esc back · ctrl+c cancel")
}

// ── multi-select ──────────────────────────────────────────

type multiScreen struct {
	title, hint string
	items       []item
	checked     []bool
	cursor      int
	err         error
	onDone      func(selected []string) tea.Cmd
}

func newMulti(title, hint string, items []item, preselect map[string]bool, onDone func([]string) tea.Cmd) *multiScreen {
	m := &multiScreen{title: title, hint: hint, items: items, checked: make([]bool, len(items)), onDone: onDone}
	for i, it := range items {
		m.checked[i] = preselect[it.Value]
	}
	return m
}

func (m *multiScreen) Init() tea.Cmd { return nil }

func (m *multiScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.items)-1)
	case " ", "x":
		m.checked[m.cursor] = !m.checked[m.cursor]
		m.err = nil
	case "enter":
		var sel []string
		for i, it := range m.items {
			if m.checked[i] {
				sel = append(sel, it.Value)
			}
		}
		if len(sel) == 0 {
			m.err = errors.New("select at least one (space toggles)")
			return m, nil
		}
		return m, m.onDone(sel)
	}
	return m, nil
}

func (m *multiScreen) View() string {
	var b strings.Builder
	b.WriteString(header(m.title))
	if m.hint != "" {
		b.WriteString(dimStyle.Render(m.hint) + "\n")
	}
	b.WriteString("\n")
	for i, it := range m.items {
		box := "[ ]"
		if m.checked[i] {
			box = "[x]"
		}
		line := box + " " + it.Label
		if i == m.cursor {
			line = curStyle.Render("› " + line)
		} else {
			line = "  " + line
		}
		b.WriteString(line + "\n")
	}
	if d := m.items[m.cursor].Desc; d != "" {
		b.WriteString("\n" + boxStyle.Render(d) + "\n")
	}
	if m.err != nil {
		b.WriteString("\n" + errStyle.Render(m.err.Error()) + "\n")
	}
	return b.String() + "\n" + dimStyle.Render("↑/↓ move · space toggle · enter continue · esc back · ctrl+c quit")
}

// ── reorder ───────────────────────────────────────────────

type orderScreen struct {
	title, hint string
	items       []item
	cursor      int
	onDone      func(ordered []string) tea.Cmd
}

func newOrder(title, hint string, items []item, onDone func([]string) tea.Cmd) *orderScreen {
	return &orderScreen{title: title, hint: hint, items: append([]item(nil), items...), onDone: onDone}
}

func (o *orderScreen) Init() tea.Cmd { return nil }

func (o *orderScreen) swap(i, j int) {
	if j < 0 || j >= len(o.items) {
		return
	}
	o.items[i], o.items[j] = o.items[j], o.items[i]
	o.cursor = j
}

func (o *orderScreen) Update(msg tea.Msg) (screen, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return o, nil
	}
	switch k.String() {
	case "up":
		o.cursor = max(o.cursor-1, 0)
	case "down":
		o.cursor = min(o.cursor+1, len(o.items)-1)
	case "shift+up", "K", "u":
		o.swap(o.cursor, o.cursor-1)
	case "shift+down", "J", "d":
		o.swap(o.cursor, o.cursor+1)
	case "enter":
		out := make([]string, len(o.items))
		for i, it := range o.items {
			out[i] = it.Value
		}
		return o, o.onDone(out)
	}
	return o, nil
}

func (o *orderScreen) View() string {
	var b strings.Builder
	b.WriteString(header(o.title))
	if o.hint != "" {
		b.WriteString(dimStyle.Render(o.hint) + "\n")
	}
	b.WriteString("\n")
	for i, it := range o.items {
		tag := fmt.Sprintf("%d. %s", i+1, it.Label)
		if i == 0 {
			tag += okStyle.Render("  ← boots by default")
		}
		if i == o.cursor {
			tag = curStyle.Render("› ") + tag
		} else {
			tag = "  " + tag
		}
		b.WriteString(tag + "\n")
	}
	return b.String() + "\n" + dimStyle.Render("↑/↓ select · shift+↑/↓ (or u/d) move · enter accept · esc back · ctrl+c quit")
}
