package tui

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/ShubhamJ010/ghid-cli/internal/adb"
	"github.com/ShubhamJ010/ghid-cli/internal/library"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Actions are host-side callbacks the dashboard uses. The Android app remains
// the source of truth; this UI lists cached items, sends commands, and saves
// new combos/payloads to the phone through the host callbacks.
type Actions struct {
	Status       func() adb.GatewayStatus
	Combos       func() []library.Combo
	Payloads     func() []library.Payload
	Send         func(name string) error
	Quick        func(text string) error
	SaveCombo    func(name, sequence, osName string) error
	SavePayload  func(name, value, ptype string, secure bool) error
	Refresh      func() error
	SwitchTarget func() (string, error)
	FallbackOS   func() string
}

type row struct {
	kind   string // combo or payload
	name   string
	expr   string // combo name or {PAYLOAD} sequence sent on Enter
	badge  string
	detail string
	fav    bool
}

type formState struct {
	kind   string // combo or payload
	focus  int
	inputs []textinput.Model
	labels []string
	os     int
	ptype  int
	secure bool
	err    string
}

type model struct {
	actions       Actions
	combos        []row
	payloads      []row
	section       int // 0 combos, 1 payloads
	sectionCursor [2]int
	cursor        int
	width         int
	activeOS      string
	statusLine    string
	message       string
	quick         bool
	input         textinput.Model
	suggestions   []string
	suggestIndex  int
	form          *formState
}

var comboOSOptions = []string{library.OSWindows, library.OSMacOS, library.OSLinux}

func newFormInput(placeholder string) textinput.Model {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = placeholder
	input.CharLimit = 256
	input.Width = 56
	return input
}

func (f *formState) fieldCount() int {
	if f.kind == "combo" {
		return len(f.inputs) + 1
	}
	return len(f.inputs) + 2
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	dimStyle   = lipgloss.NewStyle().Faint(true)
	selStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
)

func Run(actions Actions) error {
	input := textinput.New()
	input.Placeholder = "quick send..."
	input.CharLimit = 256
	m := &model{actions: actions, input: input}
	m.reload()
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func (m *model) rows() []row {
	if m.section == 1 {
		return m.payloads
	}
	return m.combos
}

func (m *model) switchSection() {
	m.sectionCursor[m.section] = m.cursor
	m.section = 1 - m.section
	m.cursor = m.sectionCursor[m.section]
	m.clampCursor()
}

func (m *model) clampCursor() {
	count := len(m.rows())
	if m.cursor >= count {
		m.cursor = count - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *model) reload() {
	m.combos = nil
	m.payloads = nil
	status := adb.GatewayStatus{State: "OFFLINE"}
	if m.actions.Status != nil {
		status = m.actions.Status()
	}
	state := status.State
	if state == "" {
		state = "OFFLINE"
	}
	activeOS, err := library.NormalizeOS(status.OS)
	if err != nil {
		activeOS = library.OSWindows
		if m.actions.FallbackOS != nil {
			if fallback, err := library.NormalizeOS(m.actions.FallbackOS()); err == nil {
				activeOS = fallback
			}
		}
	}
	if m.actions.Combos != nil {
		for _, c := range m.actions.Combos() {
			if library.NormalizeOSDefault(c.OS) != activeOS {
				continue
			}
			m.combos = append(m.combos, row{
				kind:   "combo",
				name:   c.Name,
				expr:   c.Name,
				badge:  c.Badge(),
				detail: c.Sequence,
				fav:    c.Favorite,
			})
		}
	}
	if m.actions.Payloads != nil {
		for _, p := range m.actions.Payloads() {
			source := "stored"
			if p.Secure {
				source = "keystore"
			} else if strings.EqualFold(p.Type, "raw") {
				source = "raw"
			}
			m.payloads = append(m.payloads, row{
				kind:   "payload",
				name:   strings.ToUpper(p.Name),
				expr:   "{" + p.Name + "}",
				detail: p.EffectiveType() + "  " + source,
			})
		}
	}
	m.activeOS = activeOS
	m.statusLine = fmt.Sprintf("Link: %s  target: %s [%s]  os: %s", state, status.Target, status.Address, activeOS)
	m.clampCursor()
}

func (m *model) Init() tea.Cmd { return nil }

func validPayloadName(name string) bool {
	if name == "" || name[0] < 'A' || name[0] > 'Z' {
		return false
	}
	for _, r := range name[1:] {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func payloadToken(text []rune, cursor int) (int, string, int, bool) {
	if cursor < 0 || cursor > len(text) {
		return 0, "", 0, false
	}
	open := -1
	for i := cursor - 1; i >= 0; i-- {
		if text[i] == '{' {
			if i > 0 && text[i-1] == '{' {
				return 0, "", 0, false
			}
			open = i
			break
		}
		if text[i] == '}' {
			return 0, "", 0, false
		}
	}
	if open < 0 {
		return 0, "", 0, false
	}
	typed := text[open+1 : cursor]
	for _, r := range typed {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			return 0, "", 0, false
		}
	}
	end := cursor
	if end < len(text) && text[end] == '}' {
		end++
	}
	return open, strings.ToUpper(string(typed)), end, true
}

func (m *model) activeSuggestionInput() *textinput.Model {
	if m.quick {
		return &m.input
	}
	if m.form != nil && m.form.kind == "combo" && m.form.focus == 1 {
		return &m.form.inputs[1]
	}
	return nil
}

func (m *model) updateSuggestions() {
	m.suggestions = nil
	m.suggestIndex = 0
	input := m.activeSuggestionInput()
	if input == nil || m.actions.Payloads == nil {
		return
	}
	runes := []rune(input.Value())
	open, prefix, _, ok := payloadToken(runes, input.Position())
	if !ok || open < 0 {
		return
	}
	seen := map[string]bool{}
	for _, p := range m.actions.Payloads() {
		name := strings.ToUpper(strings.TrimSpace(p.Name))
		if !validPayloadName(name) || seen[name] {
			continue
		}
		if prefix != "" && !strings.HasPrefix(name, prefix) {
			continue
		}
		seen[name] = true
		m.suggestions = append(m.suggestions, name)
	}
	sort.Strings(m.suggestions)
}

func (m *model) acceptSuggestion(name string) {
	input := m.activeSuggestionInput()
	if input == nil {
		return
	}
	runes := []rune(input.Value())
	open, _, end, ok := payloadToken(runes, input.Position())
	if !ok {
		return
	}
	replacement := "{" + name + "}"
	updated := string(runes[:open]) + replacement + string(runes[end:])
	input.SetValue(updated)
	input.SetCursor(open + len([]rune(replacement)))
	m.updateSuggestions()
}

func (m *model) startForm(kind string) tea.Cmd {
	m.quick = false
	m.suggestions = nil
	m.message = ""
	f := &formState{kind: kind}
	if kind == "combo" {
		f.labels = []string{"Name", "Sequence"}
		f.inputs = []textinput.Model{
			newFormInput("combo name"),
			newFormInput("{win+s}notepad{enter}"),
		}
		f.os = 0
		for i, option := range comboOSOptions {
			if option == m.activeOS {
				f.os = i
				break
			}
		}
	} else {
		f.labels = []string{"Name", "Value"}
		f.inputs = []textinput.Model{
			newFormInput("payload name"),
			newFormInput("value"),
		}
	}
	m.form = f
	return m.focusFormField(0)
}

func (m *model) focusFormField(idx int) tea.Cmd {
	f := m.form
	if f == nil {
		return nil
	}
	count := f.fieldCount()
	if count == 0 {
		return nil
	}
	f.focus = (idx%count + count) % count
	var cmd tea.Cmd
	for i := range f.inputs {
		if i == f.focus {
			cmd = f.inputs[i].Focus()
		} else {
			f.inputs[i].Blur()
		}
	}
	m.updateSuggestions()
	return cmd
}

func (m *model) submitForm() (tea.Model, tea.Cmd) {
	f := m.form
	if f == nil {
		return m, nil
	}
	name := strings.TrimSpace(f.inputs[0].Value())
	if name == "" {
		f.err = "Name is required"
		return m, nil
	}
	if f.kind == "combo" {
		sequence := strings.TrimSpace(f.inputs[1].Value())
		if sequence == "" {
			f.err = "Sequence is required"
			return m, nil
		}
		if m.actions.SaveCombo == nil {
			f.err = "Saving is unavailable"
			return m, nil
		}
		osName := comboOSOptions[f.os]
		if err := m.actions.SaveCombo(name, sequence, osName); err != nil {
			f.err = err.Error()
			return m, nil
		}
		m.form = nil
		m.suggestions = nil
		m.reload()
		m.message = okStyle.Render("Saved combo " + name)
		return m, nil
	}
	if m.actions.SavePayload == nil {
		f.err = "Saving is unavailable"
		return m, nil
	}
	ptype := "type"
	if f.ptype == 1 {
		ptype = "raw"
	}
	if err := m.actions.SavePayload(name, f.inputs[1].Value(), ptype, f.secure); err != nil {
		f.err = err.Error()
		return m, nil
	}
	displayName := name
	if clean, err := library.ValidatePayloadName(name); err == nil {
		displayName = clean
	}
	m.form = nil
	m.suggestions = nil
	m.reload()
	m.message = okStyle.Render("Saved payload {" + strings.ToUpper(displayName) + "}")
	return m, nil
}

func (m *model) updateForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.form
	key := msg.String()
	if key == "esc" {
		m.form = nil
		m.suggestions = nil
		m.message = ""
		return m, nil
	}
	if key == "enter" {
		return m.submitForm()
	}
	f.err = ""
	if key == "tab" && len(m.suggestions) > 0 {
		m.acceptSuggestion(m.suggestions[m.suggestIndex])
		return m, nil
	}
	if (key == "shift+tab" || key == "up" || key == "down") && len(m.suggestions) > 0 {
		step := 1
		if key == "shift+tab" || key == "up" {
			step = -1
		}
		m.suggestIndex = (m.suggestIndex + step + len(m.suggestions)) % len(m.suggestions)
		return m, nil
	}
	if key == "tab" {
		return m, m.focusFormField(f.focus + 1)
	}
	if key == "shift+tab" {
		return m, m.focusFormField(f.focus - 1)
	}
	if f.focus < len(f.inputs) {
		var cmd tea.Cmd
		f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
		m.updateSuggestions()
		return m, cmd
	}
	option := f.focus - len(f.inputs)
	step := 0
	if key == "left" || key == "h" {
		step = -1
	} else if key == "right" || key == "l" || key == " " {
		step = 1
	}
	if f.kind == "combo" {
		f.os = (f.os + step + len(comboOSOptions)) % len(comboOSOptions)
	} else if option == 0 && step != 0 {
		f.ptype = (f.ptype + step + 2) % 2
	} else if option == 1 && step != 0 {
		f.secure = !f.secure
		if f.secure {
			f.inputs[1].EchoMode = textinput.EchoPassword
		} else {
			f.inputs[1].EchoMode = textinput.EchoNormal
		}
	}
	return m, nil
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.form != nil {
			return m.updateForm(msg)
		}
		if m.quick {
			switch msg.String() {
			case "esc":
				m.quick = false
				m.input.Blur()
				m.suggestions = nil
				return m, nil
			case "enter":
				text := m.input.Value()
				m.quick = false
				m.input.Blur()
				m.input.SetValue("")
				m.suggestions = nil
				if text != "" && m.actions.Quick != nil {
					if err := m.actions.Quick(text); err != nil {
						m.message = errStyle.Render("Quick send failed: " + err.Error())
					} else {
						m.message = okStyle.Render("Quick sent " + fmt.Sprintf("%d", len([]rune(text))) + " chars")
					}
				}
				return m, nil
			case "tab":
				if len(m.suggestions) > 0 {
					m.acceptSuggestion(m.suggestions[m.suggestIndex])
					return m, nil
				}
			case "down":
				if len(m.suggestions) > 0 {
					m.suggestIndex = (m.suggestIndex + 1) % len(m.suggestions)
					return m, nil
				}
			case "up", "shift+tab":
				if len(m.suggestions) > 0 {
					m.suggestIndex = (m.suggestIndex - 1 + len(m.suggestions)) % len(m.suggestions)
					return m, nil
				}
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			m.updateSuggestions()
			return m, cmd
		}
		switch msg.String() {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.rows())-1 {
				m.cursor++
			}
		case "tab", "p":
			m.switchSection()
		case "n":
			kind := "combo"
			if m.section == 1 {
				kind = "payload"
			}
			return m, m.startForm(kind)
		case "r":
			if m.actions.Refresh != nil {
				if err := m.actions.Refresh(); err != nil {
					m.message = errStyle.Render("Refresh failed: " + err.Error())
				} else {
					m.message = okStyle.Render("Cache refreshed from phone")
					m.reload()
				}
			}
		case "t":
			if m.actions.SwitchTarget != nil {
				target, err := m.actions.SwitchTarget()
				if err != nil {
					m.message = errStyle.Render("Switch target failed: " + err.Error())
				} else {
					m.message = okStyle.Render("Target: " + target)
					m.reload()
				}
			}
		case "q":
			m.quick = true
			m.suggestions = nil
			m.input.Focus()
			return m, textinput.Blink
		case "enter":
			rows := m.rows()
			if m.cursor >= len(rows) || len(rows) == 0 {
				return m, nil
			}
			selected := rows[m.cursor]
			if m.actions.Send == nil {
				return m, nil
			}
			if err := m.actions.Send(selected.expr); err != nil {
				m.message = errStyle.Render("Send failed: " + err.Error())
			} else {
				m.message = okStyle.Render("Sent " + selected.name)
			}
		}
	}
	return m, nil
}

func padCell(s string, width int) string {
	if gap := width - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

func fitCell(s string, width int) string {
	if width <= 0 || lipgloss.Width(s) <= width {
		return s
	}
	runes := []rune(s)
	for len(runes) > 0 && lipgloss.Width(string(runes)) > width-1 {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + "…"
}

func (m *model) renderCombos(rows []row) []string {
	badgeWidth, nameWidth := 0, 0
	for _, r := range rows {
		if w := lipgloss.Width(r.badge); w > badgeWidth {
			badgeWidth = w
		}
		if w := lipgloss.Width(r.name); w > nameWidth {
			nameWidth = w
		}
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		fav := "  "
		if r.fav {
			fav = "★ "
		}
		name := padCell(r.name, nameWidth)
		headerWidth := 2 + 2 + badgeWidth + 2
		if badgeWidth == 0 {
			headerWidth -= 2
		}
		detail := dimStyle.Render(fitCell(r.detail, 0))
		if m.width > 0 {
			detail = dimStyle.Render(fitCell(r.detail, m.width-headerWidth-nameWidth-2))
		}
		if i == m.cursor {
			lines[i] = selStyle.Render("> ") + fav + padCell(selStyle.Render(r.badge), badgeWidth) + "  " + selStyle.Render(name) + "  " + detail
		} else {
			lines[i] = "  " + fav + padCell(r.badge, badgeWidth) + "  " + name + "  " + detail
		}
	}
	return lines
}

func (m *model) renderPayloads(rows []row) []string {
	nameWidth, typeWidth := 6, 4
	for _, r := range rows {
		if w := lipgloss.Width("{" + r.name + "}"); w > nameWidth {
			nameWidth = w
		}
		if w := lipgloss.Width(r.detail); w > typeWidth {
			typeWidth = w
		}
	}
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, "  "+dimStyle.Render(padCell("NAME", nameWidth+2)+padCell("TYPE", 7)+padCell("SOURCE", typeWidth)))
	for i, r := range rows {
		token := "{" + r.name + "}"
		name := padCell(token, nameWidth)
		meta := r.detail
		if idx := strings.Index(meta, "  "); idx >= 0 {
			kind, source := meta[:idx], meta[idx+2:]
			meta = padCell(kind, 6) + " " + padCell(source, typeWidth)
		}
		if i == m.cursor {
			lines = append(lines, selStyle.Render("> ")+padCell(selStyle.Render(name), nameWidth+2)+dimStyle.Render(meta))
		} else {
			lines = append(lines, "  "+padCell(name, nameWidth+2)+dimStyle.Render(meta))
		}
	}
	return lines
}

func (m *model) renderForm() string {
	f := m.form
	var b strings.Builder
	title := "New combo"
	if f.kind == "payload" {
		title = "New payload"
	}
	b.WriteString("  " + titleStyle.Render(title) + "\n\n")
	for i, input := range f.inputs {
		label := padCell(f.labels[i], 10)
		if i == f.focus {
			label = selStyle.Render(label)
		} else {
			label = dimStyle.Render(label)
		}
		b.WriteString("  " + label + " " + input.View() + "\n")
	}
	option := func(idx int, label, value string) {
		focused := f.focus == len(f.inputs)+idx
		cell := padCell(label, 10)
		if focused {
			cell = selStyle.Render(cell)
			value = selStyle.Render(value)
		} else {
			cell = dimStyle.Render(cell)
		}
		b.WriteString("  " + cell + " ‹ " + value + " ›\n")
	}
	if f.kind == "combo" {
		option(0, "OS", comboOSOptions[f.os])
	} else {
		ptype := "type"
		if f.ptype == 1 {
			ptype = "raw"
		}
		option(0, "Type", ptype)
		secure := "no"
		if f.secure {
			secure = "yes"
		}
		option(1, "Keystore", secure)
	}
	if len(m.suggestions) > 0 {
		parts := make([]string, len(m.suggestions))
		for i, name := range m.suggestions {
			label := "{" + name + "}"
			if i == m.suggestIndex {
				parts[i] = selStyle.Render(label)
			} else {
				parts[i] = dimStyle.Render(label)
			}
		}
		b.WriteString("\n  " + dimStyle.Render("Tab insert: ") + strings.Join(parts, "  ") + "\n")
	}
	if f.err != "" {
		b.WriteString("\n  " + errStyle.Render(f.err) + "\n")
	}
	b.WriteString("\n" + dimStyle.Render("enter save  tab next  ←/→ change option  esc cancel"))
	return b.String()
}

func (m *model) View() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("GhostHID") + "  " + dimStyle.Render(m.statusLine) + "\n\n")
	if m.form != nil {
		b.WriteString(m.renderForm())
		return b.String()
	}
	combosTab := dimStyle.Render(fmt.Sprintf("Combos (%d)", len(m.combos)))
	payloadsTab := dimStyle.Render(fmt.Sprintf("Payloads (%d)", len(m.payloads)))
	if m.section == 0 {
		combosTab = selStyle.Render(fmt.Sprintf("Combos (%d)", len(m.combos)))
	} else {
		payloadsTab = selStyle.Render(fmt.Sprintf("Payloads (%d)", len(m.payloads)))
	}
	b.WriteString("  " + combosTab + "   " + payloadsTab + "\n\n")
	rows := m.rows()
	if len(rows) == 0 {
		b.WriteString(dimStyle.Render("  No cached items for this section. Press r to refresh from the phone.") + "\n")
	} else if m.section == 0 {
		b.WriteString(strings.Join(m.renderCombos(rows), "\n") + "\n")
	} else {
		b.WriteString(strings.Join(m.renderPayloads(rows), "\n") + "\n")
	}
	if m.quick {
		b.WriteString("\nQuick send: " + m.input.View())
		if len(m.suggestions) > 0 {
			parts := make([]string, len(m.suggestions))
			for i, name := range m.suggestions {
				label := "{" + name + "}"
				if i == m.suggestIndex {
					parts[i] = selStyle.Render(label)
				} else {
					parts[i] = dimStyle.Render(label)
				}
			}
			b.WriteString("\n  " + dimStyle.Render("Tab insert: ") + strings.Join(parts, "  "))
		}
	}
	if m.message != "" {
		b.WriteString("\n\n" + m.message)
	}
	hint := "enter send  ↑/↓ move  n new  tab/p payloads  t target  q quick send  r refresh  ctrl+c quit"
	if m.section == 1 {
		hint = "enter send {PAYLOAD}  ↑/↓ move  n new  tab/p combos  t target  q quick send  r refresh  ctrl+c quit"
	}
	if m.quick && len(m.suggestions) > 0 {
		hint = "tab insert payload  ↑/↓ choose  esc cancel  enter send"
	}
	b.WriteString("\n\n" + dimStyle.Render(hint))
	return b.String()
}
