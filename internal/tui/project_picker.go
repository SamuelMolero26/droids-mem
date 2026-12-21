package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// projectEntry is one picker row: the synthetic "all projects" row carries an
// empty slug (no filter); every other row is one project from the census.
type projectEntry struct {
	slug  string
	label string
	count int
}

// projectEntries is the unfiltered picker list: "all projects" first, then
// every project in the corpus census (alphabetical — ListTaskTypes' order).
func (m Model) projectEntries() []projectEntry {
	entries := make([]projectEntry, 0, len(m.taskTypes)+1)
	entries = append(entries, projectEntry{label: "all projects", count: m.total})
	for _, tt := range m.taskTypes {
		entries = append(entries, projectEntry{slug: tt.TaskType, label: tt.TaskType, count: tt.Count})
	}
	return entries
}

// filteredProjects narrows the picker list by the typed filter: a
// case-insensitive substring match on the row label (so "all" also finds the
// synthetic row). An empty filter shows everything.
func (m Model) filteredProjects() []projectEntry {
	q := strings.ToLower(strings.TrimSpace(m.projectInput.Value()))
	entries := m.projectEntries()
	if q == "" {
		return entries
	}
	out := entries[:0]
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.label), q) {
			out = append(out, e)
		}
	}
	return out
}

// projectPageSize is how many picker rows the dialog shows at once. It tracks
// the terminal height so the dialog (title + filter + rows + hint + border +
// a spare row) fills its pane without overflowing it, capped at 20 rows.
func (m Model) projectPageSize() int {
	if m.height <= 0 {
		return 20
	}
	return min(20, max(1, m.height-15))
}

// openProjectPicker enters picker mode with the cursor on the active filter
// (all projects when none is set), so re-opening starts where you left off.
func (m *Model) openProjectPicker() {
	m.mode = modeProject
	m.projectInput.SetValue("")
	m.projectInput.Focus()
	m.projectCursor = 0
	for i, e := range m.filteredProjects() {
		if e.slug == m.query.taskType {
			m.projectCursor = i
			break
		}
	}
	m.projectOffset = 0
	m.clampProjectCursor()
}

// clampProjectCursor keeps the cursor inside the filtered list and scrolls
// the window so the cursor row is visible.
func (m *Model) clampProjectCursor() {
	n := len(m.filteredProjects())
	if n == 0 {
		m.projectCursor, m.projectOffset = 0, 0
		return
	}
	m.projectCursor = min(max(m.projectCursor, 0), n-1)
	page := m.projectPageSize()
	switch {
	case m.projectCursor < m.projectOffset:
		m.projectOffset = m.projectCursor
	case m.projectCursor >= m.projectOffset+page:
		m.projectOffset = m.projectCursor - page + 1
	}
	if m.projectOffset > max(0, n-page) {
		m.projectOffset = max(0, n-page)
	}
}

// handleProjectKey owns keys while the picker is open (dispatched from
// handleKey before the normal flow): arrows/paging move, typing filters,
// enter applies, esc cancels without touching the active filter.
func (m Model) handleProjectKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeNormal
		return m, nil
	case "enter":
		entries := m.filteredProjects()
		if m.projectCursor < 0 || m.projectCursor >= len(entries) {
			return m, nil // nothing matches the filter — stay open
		}
		m.query.taskType = entries[m.projectCursor].slug
		m.mode = modeNormal
		m.gen++
		return m, m.loadCmd(m.gen, m.query)
	case "up":
		m.projectCursor--
	case "down":
		m.projectCursor++
	case "pgup":
		m.projectCursor -= m.projectPageSize()
	case "pgdown":
		m.projectCursor += m.projectPageSize()
	case "home":
		m.projectCursor = 0
	case "end":
		m.projectCursor = len(m.filteredProjects()) - 1
	default: // keystrokes edit the filter; a changed filter restarts at the top
		var cmd tea.Cmd
		before := m.projectInput.Value()
		m.projectInput, cmd = m.projectInput.Update(msg)
		if m.projectInput.Value() != before {
			m.projectCursor, m.projectOffset = 0, 0
		}
		return m, cmd
	}
	m.clampProjectCursor()
	return m, nil
}

// projectDialog renders the picker: a filter line, one scrollable window of
// rows (cursor marked), and the key hints.
func (m Model) projectDialog() string {
	entries := m.filteredProjects()
	page := m.projectPageSize()
	offset := min(m.projectOffset, max(0, len(entries)-page))

	width := max(24, min(76, m.width*3/4))
	if m.width <= 0 {
		width = 76
	}
	labelW := max(10, width-8) // room for the cursor gutter and the count

	var b strings.Builder
	b.WriteString(titleStyle.Render("Select project"))
	b.WriteString("\n")
	b.WriteString(displayText(m.projectInput.View()))
	b.WriteString("\n\n")
	if len(entries) == 0 {
		b.WriteString(metaStyle.Render("no projects match " + strconv.Quote(displayText(m.projectInput.Value()))))
		b.WriteString("\n")
	}
	for i := offset; i < min(offset+page, len(entries)); i++ {
		e := entries[i]
		label := truncate(displayText(e.label), labelW)
		count := countStyle.Render(strconv.Itoa(e.count))
		if i == m.projectCursor {
			b.WriteString(sidebarSel.Render("▸ "+label) + " " + count)
		} else {
			b.WriteString("  " + sidebarUnsel.Render(label) + " " + count)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n")
	b.WriteString(footerKey.Render("↑↓") + footerStyle.Render(" move  ") +
		footerKey.Render("type") + footerStyle.Render(" filter  ") +
		footerKey.Render("↵") + footerStyle.Render(" select  ") +
		footerKey.Render("esc") + footerStyle.Render(" cancel"))
	if len(entries) > page {
		b.WriteString("\n" + metaStyle.Render(fmt.Sprintf("%d projects · showing %d–%d", len(entries), offset+1, min(offset+page, len(entries)))))
	}
	return projectBox.Width(width).Render(b.String())
}
