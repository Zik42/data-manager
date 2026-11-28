package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Zik42/data-manager/internal/opener"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

type mode int

const (
	modeNormal mode = iota
	modeFilter
	modeInput
	modeConfirm
	modeHelp
)

type action int

const (
	actionNone action = iota
	actionImport
	actionRename
	actionTags
	actionNote
	actionExport
	actionDeleteSoft
	actionDeleteHard
	actionRehash
)

type sortMode int

const (
	sortImported sortMode = iota
	sortName
	sortSize
	sortType
)

func (s sortMode) String() string {
	switch s {
	case sortName:
		return "name"
	case sortSize:
		return "size"
	case sortType:
		return "type"
	default:
		return "imported"
	}
}

type deletedRef struct {
	vault *vault.Vault
	id    string
}

type actionDoneMsg struct {
	err      error
	message  string
	selectID string
}

type yaziDoneMsg struct {
	err error
}

type pickerDoneMsg struct {
	err     error
	chooser string
}

type Model struct {
	backend Backend
	styles  styles

	table      table.Model
	input      textinput.Model
	inputTitle string
	spinner    spinner.Model

	width  int
	height int

	items    []item
	filtered []item
	filter   string
	sort     sortMode

	mode   mode
	action action
	target item

	status    string
	statusErr bool
	busy      bool
	warnings  []error

	lastDeleted *deletedRef
}

func New(backend Backend, color bool) Model {
	if backend.Default == nil && len(backend.Vaults) > 0 {
		backend.Default = backend.Vaults[0]
	}
	m := Model{
		backend: backend,
		styles:  newStyles(color),
		width:   100,
		height:  30,
		sort:    sortImported,
	}
	t := table.New(
		table.WithFocused(true),
		table.WithStyles(newTableStyles(color)),
	)
	m.table = t
	m.input = textinput.New()
	m.input.Prompt = "› "
	m.input.CharLimit = 4096
	m.input.Width = 60
	m.input.Placeholder = ""
	m.spinner = spinner.New(spinner.WithSpinner(spinner.MiniDot))
	if color {
		m.input.PromptStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("12"))
		m.input.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("15"))
	}
	m.reload("")
	return m
}

func Run(backend Backend, color bool) error {
	if len(backend.Vaults) == 0 {
		return fmt.Errorf("no usable vaults")
	}
	if !terminal() {
		return fmt.Errorf("the dashboard needs an interactive terminal")
	}
	program := tea.NewProgram(New(backend, color), tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func terminal() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m *Model) reload(selectID string) {
	if selectID == "" {
		if it, ok := m.selected(); ok {
			selectID = it.Entry.ID
		}
	}
	items, warnings := m.backend.load()
	m.items = items
	m.warnings = warnings
	m.applyView(selectID)
}

func (m *Model) applyView(selectID string) {
	if selectID == "" {
		if it, ok := m.selected(); ok {
			selectID = it.Entry.ID
		}
	}
	filter := strings.ToLower(strings.TrimSpace(m.filter))
	m.filtered = m.filtered[:0]
	for _, it := range m.items {
		if filter != "" && !matches(it, filter) {
			continue
		}
		m.filtered = append(m.filtered, it)
	}
	sortItems(m.filtered, m.sort)

	rows := make([]table.Row, 0, len(m.filtered))
	for _, it := range m.filtered {
		rows = append(rows, table.Row{
			shortID(it.Entry.ID),
			truncate(it.Entry.Name, 48),
			string(it.Entry.Kind),
			ui.HumanSize(it.Entry.Size),
			formatTags(it.Entry.Tags),
			it.Vault.Name(),
		})
	}
	m.table.SetColumns(m.columns())
	m.table.SetRows(rows)
	m.resizeTable()
	if selectID != "" {
		for i, it := range m.filtered {
			if it.Entry.ID == selectID {
				m.table.SetCursor(i)
				return
			}
		}
	}
	if len(m.filtered) > 0 {
		m.table.SetCursor(0)
	}
}

func (m *Model) resizeTable() {
	if m.width < 20 {
		m.width = 20
	}
	m.table.SetWidth(m.width)
	h := m.height - 11
	if h < 3 {
		h = 3
	}
	m.table.SetHeight(h)
	m.input.Width = m.width - 16
	if m.input.Width < 20 {
		m.input.Width = 20
	}
}

func (m *Model) columns() []table.Column {
	idW := 18
	if m.width < 90 {
		idW = 14
	}
	typeW, sizeW, tagW, vaultW := 5, 9, 16, 10
	nameW := m.width - (idW + typeW + sizeW + tagW + vaultW + 12)
	if nameW < 14 {
		nameW = 14
	}
	return []table.Column{
		{Title: "ID", Width: idW},
		{Title: "NAME", Width: nameW},
		{Title: "TYPE", Width: typeW},
		{Title: "SIZE", Width: sizeW},
		{Title: "TAGS", Width: tagW},
		{Title: "VAULT", Width: vaultW},
	}
}

func (m Model) selected() (item, bool) {
	cursor := m.table.Cursor()
	if cursor < 0 || cursor >= len(m.filtered) {
		return item{}, false
	}
	return m.filtered[cursor], true
}

func (m Model) selectedID() string {
	if it, ok := m.selected(); ok {
		return it.Entry.ID
	}
	return ""
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.applyView(m.selectedID())
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
		return m.handleKey(msg)
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.busy {
			return m, cmd
		}
		return m, nil
	case actionDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.setStatus(msg.err.Error(), true)
		} else {
			m.setStatus(msg.message, false)
		}
		m.reload(msg.selectID)
		return m, nil
	case yaziDoneMsg:
		m.busy = false
		if msg.err != nil {
			m.setStatus(msg.err.Error(), true)
		} else {
			m.setStatus("returned from yazi", false)
		}
		m.reload("")
		return m, nil
	case pickerDoneMsg:
		m.busy = false
		paths, readErr := opener.ReadYaziChooser(msg.chooser)
		_ = os.Remove(msg.chooser)
		if msg.err != nil {
			m.setStatus(msg.err.Error(), true)
			return m, nil
		}
		if readErr != nil {
			m.setStatus(readErr.Error(), true)
			return m, nil
		}
		if len(paths) == 0 {
			m.setStatus("no files selected", false)
			return m, nil
		}
		m.busy = true
		m.status = fmt.Sprintf("importing %d selected path(s)...", len(paths))
		m.statusErr = false
		backend := m.backend
		return m, tea.Batch(func() tea.Msg {
			var imported int
			var lastID string
			var firstErr error
			for _, path := range paths {
				it, err := backend.importPath(path)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				imported++
				lastID = it.Entry.ID
			}
			if firstErr != nil {
				return actionDoneMsg{
					err:      fmt.Errorf("imported %d of %d paths: %w", imported, len(paths), firstErr),
					selectID: lastID,
				}
			}
			return actionDoneMsg{
				message:  fmt.Sprintf("imported %d path(s)", imported),
				selectID: lastID,
			}
		}, m.spinner.Tick)
	}

	if m.mode == modeInput || m.mode == modeFilter {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if m.mode == modeFilter {
			m.filter = m.input.Value()
			m.applyView("")
		}
		return m, cmd
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	switch m.mode {
	case modeHelp:
		m.mode = modeNormal
		return m, nil
	case modeConfirm:
		switch key {
		case "y", "enter":
			m.mode = modeNormal
			return m.executeConfirm()
		case "n", "esc":
			m.mode = modeNormal
			m.setStatus("cancelled", false)
			return m, nil
		}
		return m, nil
	case modeInput, modeFilter:
		switch key {
		case "esc":
			if m.mode == modeFilter {
				m.filter = ""
				m.applyView("")
			}
			m.mode = modeNormal
			m.input.Blur()
			return m, nil
		case "enter":
			if m.mode == modeFilter {
				m.mode = modeNormal
				m.input.Blur()
				return m, nil
			}
			return m.submitInput()
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if m.mode == modeFilter {
			m.filter = m.input.Value()
			m.applyView("")
		}
		return m, cmd
	}

	if m.busy {
		if key == "q" {
			m.setStatus("busy, please wait", true)
		}
		return m, nil
	}

	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode = modeHelp
		return m, nil
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.applyView("")
			m.setStatus("filter cleared", false)
		}
		return m, nil
	case "/":
		return m.startFilter()
	case "s":
		m.sort = (m.sort + 1) % 4
		m.applyView(m.selectedID())
		m.setStatus("sort: "+m.sort.String(), false)
		return m, nil
	case "v":
		name, err := m.backend.cycleDefault()
		if err != nil {
			m.setStatus(err.Error(), true)
		} else {
			m.setStatus("default vault: "+name, false)
			m.reload(m.selectedID())
		}
		return m, nil
	case "o", "enter":
		return m.openYazi(false)
	case "O":
		return m.openYazi(true)
	case "a":
		return m.startYaziPicker()
	case "A":
		return m.startInput(actionImport, "Import path", "", "file or directory; ~ is expanded")
	case "n":
		return m.newEmpty(vault.KindFile)
	case "N":
		return m.newEmpty(vault.KindDir)
	case "d", "D":
		return m.startDelete(key == "D")
	case "u":
		return m.undoDelete()
	case "r":
		it, ok := m.selected()
		if !ok {
			return m, nil
		}
		return m.startInput(actionRename, "Rename blob", it.Entry.Name, "new display name")
	case "t":
		it, ok := m.selected()
		if !ok {
			return m, nil
		}
		return m.startInput(actionTags, "Edit tags", strings.Join(it.Entry.Tags, ", "), "comma-separated; empty clears")
	case "m":
		it, ok := m.selected()
		if !ok {
			return m, nil
		}
		return m.startInput(actionNote, "Edit note", it.Entry.Note, "optional note")
	case "x":
		return m.startInput(actionExport, "Export destination", "", "empty = current directory")
	case "R":
		it, ok := m.selected()
		if !ok {
			return m, nil
		}
		m.target = it
		m.mode = modeConfirm
		m.action = actionRehash
		return m, nil
	case "g":
		m.table.GotoTop()
		return m, nil
	case "G":
		m.table.GotoBottom()
		return m, nil
	case "ctrl+r":
		m.reload(m.selectedID())
		m.setStatus("refreshed", false)
		return m, nil
	}

	switch key {
	case "up", "k":
		m.table.MoveUp(1)
		return m, nil
	case "down", "j":
		m.table.MoveDown(1)
		return m, nil
	case "pgup":
		m.table.MoveUp(max(1, m.table.Height()-2))
		return m, nil
	case "pgdown":
		m.table.MoveDown(max(1, m.table.Height()-2))
		return m, nil
	case "home":
		m.table.GotoTop()
		return m, nil
	case "end":
		m.table.GotoBottom()
		return m, nil
	}

	var cmd tea.Cmd
	m.table, cmd = m.table.Update(msg)
	return m, cmd
}

func (m Model) startFilter() (tea.Model, tea.Cmd) {
	m.mode = modeFilter
	m.input.Reset()
	m.input.Prompt = "filter: "
	m.input.Placeholder = "name, id, tag or vault"
	m.input.SetValue(m.filter)
	m.input.CursorEnd()
	cmd := m.input.Focus()
	m.status = ""
	return m, cmd
}

func (m Model) startInput(next action, title, value, placeholder string) (tea.Model, tea.Cmd) {
	it, ok := m.selected()
	if !ok && next != actionImport {
		m.setStatus("nothing selected", true)
		return m, nil
	}
	m.target = it
	m.mode = modeInput
	m.action = next
	m.input.Reset()
	m.input.Prompt = "› "
	m.input.Placeholder = placeholder
	m.input.SetValue(value)
	m.input.CursorEnd()
	cmd := m.input.Focus()
	m.inputTitle = title
	m.status = ""
	return m, cmd
}

func (m Model) startDelete(hard bool) (tea.Model, tea.Cmd) {
	it, ok := m.selected()
	if !ok {
		m.setStatus("nothing selected", true)
		return m, nil
	}
	m.target = it
	m.mode = modeConfirm
	if hard {
		m.action = actionDeleteHard
	} else {
		m.action = actionDeleteSoft
	}
	return m, nil
}

func (m Model) submitInput() (tea.Model, tea.Cmd) {
	value := m.input.Value()
	next := m.action
	mode := m.mode
	m.mode = modeNormal
	m.input.Blur()
	if mode == modeFilter {
		m.filter = value
		m.applyView("")
		return m, nil
	}

	switch next {
	case actionRename:
		if strings.TrimSpace(value) == "" {
			m.setStatus("name must not be empty", true)
			return m, nil
		}
		entry, err := m.backend.rename(m.target, strings.TrimSpace(value))
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		m.setStatus("renamed to "+entry.Name, false)
		m.reload(entry.ID)
	case actionTags:
		tags := splitTags(value)
		entry, err := m.backend.setTags(m.target, tags)
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		m.setStatus("tags updated", false)
		m.reload(entry.ID)
	case actionNote:
		entry, err := m.backend.setNote(m.target, strings.TrimSpace(value))
		if err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		m.setStatus("note updated", false)
		m.reload(entry.ID)
	case actionImport:
		path := strings.TrimSpace(value)
		if path == "" {
			m.setStatus("path must not be empty", true)
			return m, nil
		}
		m.busy = true
		m.setStatus("importing "+path, false)
		return m, tea.Batch(func() tea.Msg {
			it, err := m.backend.importPath(path)
			if err != nil {
				return actionDoneMsg{err: err}
			}
			return actionDoneMsg{
				message:  fmt.Sprintf("imported %s as %s", it.Entry.Name, it.Entry.ID),
				selectID: it.Entry.ID,
			}
		}, m.spinner.Tick)
	case actionExport:
		m.busy = true
		m.setStatus("exporting...", false)
		return m, tea.Batch(func() tea.Msg {
			path, err := m.backend.export(m.target, strings.TrimSpace(value))
			if err != nil {
				return actionDoneMsg{err: err}
			}
			return actionDoneMsg{message: "exported to " + path, selectID: m.target.Entry.ID}
		}, m.spinner.Tick)
	}
	return m, nil
}

func (m Model) executeConfirm() (tea.Model, tea.Cmd) {
	target := m.target
	switch m.action {
	case actionDeleteSoft, actionDeleteHard:
		hard := m.action == actionDeleteHard
		if err := m.backend.remove(target, hard); err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		if hard {
			m.setStatus("permanently deleted "+target.Entry.ID, false)
			m.lastDeleted = nil
		} else {
			m.lastDeleted = &deletedRef{vault: target.Vault, id: target.Entry.ID}
			m.setStatus("moved to trash; press u to undo", false)
		}
		m.reload("")
		return m, nil
	case actionRehash:
		m.busy = true
		m.setStatus("rehashing...", false)
		return m, tea.Batch(func() tea.Msg {
			entry, err := m.backend.rehash(target)
			if err != nil {
				return actionDoneMsg{err: err}
			}
			return actionDoneMsg{message: "rehashed " + entry.ID, selectID: entry.ID}
		}, m.spinner.Tick)
	}
	return m, nil
}

func (m Model) upsertSelected(it item) (tea.Model, tea.Cmd) {
	m.reload(it.Entry.ID)
	return m, nil
}

func (m Model) newEmpty(kind vault.Kind) (tea.Model, tea.Cmd) {
	it, err := m.backend.newEmpty(kind)
	if err != nil {
		m.setStatus(err.Error(), true)
		return m, nil
	}
	m.setStatus("created "+string(kind)+" "+it.Entry.ID, false)
	return m.upsertSelected(it)
}

func (m Model) undoDelete() (tea.Model, tea.Cmd) {
	if m.lastDeleted == nil {
		m.setStatus("nothing to undo", false)
		return m, nil
	}
	if err := m.backend.restore(m.lastDeleted.vault, m.lastDeleted.id); err != nil {
		m.setStatus(err.Error(), true)
		return m, nil
	}
	id := m.lastDeleted.id
	m.lastDeleted = nil
	m.setStatus("restored "+id, false)
	m.reload(id)
	return m, nil
}

func (m Model) startYaziPicker() (tea.Model, tea.Cmd) {
	cmd, chooser, err := opener.NewYaziPicker("")
	if err != nil {
		m.setStatus(err.Error(), true)
		return m, nil
	}
	m.busy = true
	m.status = "select files in yazi (space toggles, enter confirms)"
	m.statusErr = false
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return pickerDoneMsg{err: err, chooser: chooser}
	})
}

func (m Model) openYazi(raw bool) (tea.Model, tea.Cmd) {
	it, ok := m.selected()
	if !ok {
		return m, nil
	}
	cmd, err := opener.YaziCommand(it.Entry, it.Vault.DataPath(it.Entry.ID), raw)
	if err != nil {
		m.setStatus(err.Error(), true)
		return m, nil
	}
	m.busy = true
	m.status = "opening yazi..."
	m.statusErr = false
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return yaziDoneMsg{err: err}
	})
}

func (m *Model) setStatus(s string, isErr bool) {
	m.status = s
	m.statusErr = isErr
}

func matches(it item, filter string) bool {
	if strings.Contains(strings.ToLower(it.Entry.ID), filter) ||
		strings.Contains(strings.ToLower(it.Entry.Name), filter) ||
		strings.Contains(strings.ToLower(it.Entry.Note), filter) ||
		strings.Contains(strings.ToLower(it.Vault.Name()), filter) ||
		strings.Contains(strings.ToLower(string(it.Entry.Kind)), filter) {
		return true
	}
	for _, tag := range it.Entry.Tags {
		if strings.Contains(strings.ToLower(tag), filter) {
			return true
		}
	}
	return false
}

func sortItems(items []item, mode sortMode) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Entry, items[j].Entry
		switch mode {
		case sortName:
			an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if an != bn {
				return an < bn
			}
		case sortSize:
			if a.Size != b.Size {
				return a.Size > b.Size
			}
		case sortType:
			if a.Kind != b.Kind {
				return a.Kind < b.Kind
			}
			an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if an != bn {
				return an < bn
			}
		default:
			if !a.ImportedAt.Equal(b.ImportedAt) {
				return a.ImportedAt.After(b.ImportedAt)
			}
		}
		return a.ID < b.ID
	})
}

func splitTags(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func formatTags(tags []string) string {
	if len(tags) == 0 {
		return "-"
	}
	return strings.Join(tags, ",")
}

func shortID(id string) string {
	if len(id) > 16 {
		return id[:16]
	}
	return id
}

func truncate(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n == 1 {
		return string(r[:1])
	}
	return string(r[:n-1]) + "…"
}

func (m Model) totalSize() int64 {
	var total int64
	for _, it := range m.items {
		total += it.Entry.Size
	}
	return total
}

func (m Model) statusView() string {
	if m.busy {
		return m.spinner.View() + " " + truncate(m.status, m.width-4)
	}
	if m.status != "" {
		msg := truncate(m.status, m.width-2)
		if m.statusErr {
			return m.styles.err.Render(msg)
		}
		return m.styles.ok.Render(msg)
	}
	if len(m.warnings) > 0 {
		return m.styles.err.Render(fmt.Sprintf("%d metadata warning(s); run data doctor", len(m.warnings)))
	}
	return m.styles.dim.Render("enter/o open in yazi · ? help")
}

func (m Model) detailsView() string {
	it, ok := m.selected()
	if !ok {
		return m.styles.dim.Render("No blobs yet. Press a to import, n for an empty file, N for an empty directory.")
	}
	e := it.Entry
	label := func(s string) string { return m.styles.dim.Render(s) }
	value := func(s string) string { return m.styles.accent.Render(s) }
	line1 := fmt.Sprintf("%s %s   %s %s   %s %s", label("NAME"), value(e.Name), label("TYPE"), value(string(e.Kind)), label("SIZE"), value(ui.HumanSize(e.Size)))
	line2 := fmt.Sprintf("%s %s   %s %s", label("ID"), value(e.ID), label("VAULT"), value(it.Vault.Name()))
	if e.Kind == vault.KindDir {
		line2 += fmt.Sprintf("   %s %d", label("FILES"), e.FileCount)
	} else if e.MIME != "" {
		line2 += fmt.Sprintf("   %s %s", label("MIME"), value(e.MIME))
	}
	line3 := fmt.Sprintf("%s %s", label("PATH"), value(it.Vault.DataPath(e.ID)))
	line4 := fmt.Sprintf("%s %s", label("TAGS"), value(formatTags(e.Tags)))
	if e.Note != "" {
		line4 += fmt.Sprintf("   %s %s", label("NOTE"), value(e.Note))
	}
	return strings.Join([]string{line1, line2, line3, line4}, "\n")
}

func (m Model) headerView() string {
	line := fmt.Sprintf("data  %d blobs  %s  default: %s  sort: %s",
		len(m.items), ui.HumanSize(m.totalSize()), m.backend.defaultName(), m.sort.String())
	if m.filter != "" {
		line += "  filter: " + m.filter
	}
	return m.styles.header.Render(truncate(line, m.width-1))
}

func (m Model) footerView() string {
	return m.styles.dim.Render(truncate(
		"q quit  o open  a pick  n new  d trash  D delete  r rename  t tags  x export  R rehash  / filter  s sort  ? help",
		m.width-1,
	))
}

func (m Model) normalView() string {
	return lipgloss.JoinVertical(lipgloss.Left,
		m.headerView(),
		m.table.View(),
		m.detailsView(),
		m.statusView(),
		m.footerView(),
	)
}

func (m Model) View() string {
	switch m.mode {
	case modeHelp:
		return m.modal("Help", m.helpText())
	case modeConfirm:
		return m.modal(m.confirmTitle(), m.confirmBody())
	case modeInput:
		return m.modal(m.inputTitle, m.input.View()+"\n\n"+m.styles.dim.Render("enter confirm · esc cancel"))
	case modeFilter:
		return m.modal("Filter", m.input.View()+"\n\n"+m.styles.dim.Render("enter apply · esc clear"))
	default:
		return m.normalView()
	}
}

func (m Model) modal(title, body string) string {
	width := m.width - 8
	if width < 30 {
		width = 30
	}
	if width > 78 {
		width = 78
	}
	box := m.styles.border.
		Width(width).
		Padding(1, 2).
		Render(m.styles.title.Render(title) + "\n\n" + body)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func (m Model) confirmTitle() string {
	if m.action == actionDeleteHard {
		return "Delete permanently"
	}
	if m.action == actionDeleteSoft {
		return "Move to trash"
	}
	if m.action == actionRehash {
		return "Rehash"
	}
	return "Confirm"
}

func (m Model) confirmBody() string {
	e := m.target.Entry
	var action string
	switch m.action {
	case actionDeleteHard:
		action = "Permanently delete"
	case actionDeleteSoft:
		action = "Move to trash"
	case actionRehash:
		action = "Recompute hashes for"
	default:
		action = "Apply to"
	}
	if e == nil {
		return action + "?\n\n[y] yes · [n/esc] cancel"
	}
	name := truncate(e.Name, 50)
	return fmt.Sprintf("%s %s (%s, %s)?\n\n%s\n\n[y] yes · [n/esc] cancel",
		action, name, e.Kind, ui.HumanSize(e.Size), e.ID)
}

func (m Model) helpText() string {
	lines := []string{
		m.styles.title.Render("Navigation"),
		"  ↑/k ↓/j       move",
		"  g / G         top / bottom",
		"  /             filter",
		"  s             cycle sort",
		"",
		m.styles.title.Render("Blobs"),
		"  enter / o     open in yazi",
		"  O             open raw UUID path in yazi",
		"  a             import with yazi (multiple selection)",
		"  A             import by typed path",
		"  n / N         new empty file / directory",
		"  d / D         move to trash / delete permanently",
		"  u             undo last soft delete",
		"  r             rename",
		"  t             edit tags",
		"  m             edit note",
		"  x             export",
		"  R             rehash after an in-place edit",
		"  v             cycle default vault",
		"  ctrl+r        refresh",
		"",
		m.styles.dim.Render("Any key closes help."),
	}
	return strings.Join(lines, "\n")
}
