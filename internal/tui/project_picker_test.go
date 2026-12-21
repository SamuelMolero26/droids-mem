package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/samuelmolero26/droids-mem/internal/store"
)

func pickerModel(types ...string) Model {
	m := New(nil, "")
	m.total = 10
	for _, tt := range types {
		m.taskTypes = append(m.taskTypes, store.TaskTypeCount{TaskType: tt, Count: 1})
	}
	return m
}

func send(m Model, msg tea.KeyMsg) Model {
	next, _ := m.handleKey(msg)
	return next.(Model)
}

func runes(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestProjectPicker_ScrollAndSelect(t *testing.T) {
	types := make([]string, 0, 30)
	for i := range 30 {
		types = append(types, fmt.Sprintf("proj%02d", i))
	}
	m := pickerModel(types...)

	m = send(m, runes("p"))
	if m.mode != modeProject {
		t.Fatalf("p did not open the picker (mode %v)", m.mode)
	}
	if m.projectCursor != 0 {
		t.Fatalf("cursor = %d, want 0 (all projects)", m.projectCursor)
	}

	downs := m.projectPageSize() + 2 // past one full window: forces scrolling
	for range downs {
		m = send(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	if m.projectCursor != downs {
		t.Fatalf("cursor = %d after %d downs, want %d", m.projectCursor, downs, downs)
	}
	page := m.projectPageSize()
	if m.projectCursor < m.projectOffset || m.projectCursor >= m.projectOffset+page {
		t.Fatalf("cursor %d outside visible window [%d, %d)", m.projectCursor, m.projectOffset, m.projectOffset+page)
	}
	if m.projectOffset == 0 {
		t.Fatal("offset stayed 0 past one window — the list did not scroll")
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if want := fmt.Sprintf("proj%02d", downs-1); m.mode != modeNormal || m.query.taskType != want {
		t.Fatalf("enter: mode %v taskType %q, want normal/%s", m.mode, m.query.taskType, want)
	}
}

func TestProjectPicker_OpensOnActiveProject(t *testing.T) {
	m := pickerModel("alpha", "beta", "gamma")
	m.query.taskType = "beta"

	m = send(m, runes("p"))
	if m.projectCursor != 2 {
		t.Fatalf("cursor = %d, want 2 (beta, after all + alpha)", m.projectCursor)
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyDown}) // gamma
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.query.taskType != "gamma" {
		t.Fatalf("taskType = %q, want gamma", m.query.taskType)
	}
}

func TestProjectPicker_TypeToFilter(t *testing.T) {
	m := pickerModel("droids-mem", "dotfiles", "droids-www")
	m = send(m, runes("p"))
	m = send(m, runes("d"))
	m = send(m, runes("r"))

	entries := m.filteredProjects()
	if len(entries) != 2 || entries[0].slug != "droids-mem" || entries[1].slug != "droids-www" {
		t.Fatalf("filtered = %+v, want [droids-mem droids-www]", entries)
	}
	if m.projectCursor != 0 {
		t.Fatalf("cursor = %d after typing, want reset to 0", m.projectCursor)
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyDown})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.query.taskType != "droids-www" {
		t.Fatalf("taskType = %q, want droids-www", m.query.taskType)
	}
}

func TestProjectPicker_EscCancels(t *testing.T) {
	m := pickerModel("alpha", "beta")
	m.query.taskType = "alpha"

	m = send(m, runes("p"))
	m = send(m, tea.KeyMsg{Type: tea.KeyDown})
	m = send(m, tea.KeyMsg{Type: tea.KeyEscape})

	if m.mode != modeNormal || m.query.taskType != "alpha" {
		t.Fatalf("esc: mode %v taskType %q, want normal/alpha (unchanged)", m.mode, m.query.taskType)
	}
}

func TestProjectPicker_NoMatchAndAllProjects(t *testing.T) {
	m := pickerModel("droids-mem")
	m.query.taskType = "droids-mem"
	m = send(m, runes("p"))

	for _, r := range "zzz" {
		m = send(m, runes(string(r)))
	}
	if len(m.filteredProjects()) != 0 {
		t.Fatalf("filter zzz matched %d entries, want 0", len(m.filteredProjects()))
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeProject || m.query.taskType != "droids-mem" {
		t.Fatalf("enter on empty: mode %v taskType %q, want picker unchanged", m.mode, m.query.taskType)
	}

	// Backspacing back to an empty / "all"-matching filter restores rows.
	for range 3 {
		m = send(m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	m = send(m, runes("a"))
	m = send(m, runes("l"))
	if entries := m.filteredProjects(); len(entries) != 1 || entries[0].slug != "" {
		t.Fatalf("filter all matched %+v, want only the all-projects row", entries)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.query.taskType != "" {
		t.Fatalf("selecting all projects: taskType = %q, want empty", m.query.taskType)
	}
}

// The dialog replaces the body pane, so the frame must still fit at small
// sizes (height-1 is the layout's spare row — see layout) and the "showing
// X–Y" line must appear when the census overflows one page.
func TestProjectPicker_ViewFitsTerminal(t *testing.T) {
	for _, size := range [][2]int{{90, 30}, {60, 20}} {
		types := make([]string, 0, 25)
		for i := range 25 {
			types = append(types, fmt.Sprintf("a-very-long-project-name-%02d", i))
		}
		m := pickerModel(types...)
		m.width, m.height, m.ready = size[0], size[1], true
		m = send(m, runes("p"))

		view := m.View()
		if h := lipgloss.Height(view); h != size[1]-1 {
			t.Fatalf("%dx%d: view height %d, want %d\n%s", size[0], size[1], h, size[1]-1, view)
		}
		for i, line := range strings.Split(view, "\n") {
			if w := lipgloss.Width(line); w > size[0] {
				t.Fatalf("%dx%d: line %d width %d overflows\n%s", size[0], size[1], i, w, view)
			}
		}
		if !strings.Contains(view, "Select project") {
			t.Fatalf("%dx%d: picker title missing\n%s", size[0], size[1], view)
		}
		// The dialog is sized off the terminal (3/4 width), not a fixed 48.
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "╭") {
				if w := lipgloss.Width(strings.TrimSpace(line)); size[0] == 90 && w < 60 {
					t.Fatalf("%dx%d: dialog width %d, want >=60 at 90 cols\n%s", size[0], size[1], w, view)
				}
			}
		}
	}
}

// Deleting a project's last memory clears its filter. The list was loaded
// under that filter, so clearing it must also reload, or it stays empty.
func TestProjectFilter_VanishedProjectReloadsList(t *testing.T) {
	m := pickerModel("alpha", "beta")
	m.query.taskType = "beta"

	next, cmd := m.Update(taskTypesMsg{types: []store.TaskTypeCount{{TaskType: "alpha", Count: 1}}})
	got := next.(Model)
	if got.query.taskType != "" {
		t.Fatalf("filter still %q, want cleared", got.query.taskType)
	}
	if cmd == nil || got.gen == m.gen {
		t.Fatal("filter cleared without reloading the list")
	}
}

// Terminals draw these wider than lipgloss measures, which wraps the full-width
// row and shifts the whole frame.
func TestProjectPicker_NoMatchMessageIsDisplaySafe(t *testing.T) {
	m := pickerModel("alpha")
	m.width, m.height, m.ready = 97, 43, true
	m = send(m, runes("p"))
	m = send(m, runes("x\u00ad🇦🏽"))

	view := m.View()
	if !strings.Contains(view, `no projects match "xA"`) {
		t.Fatalf("no-match message is not display-safe\n%s", view)
	}
}

// A shorter window shows fewer rows, so the scroll window must follow the
// cursor or enter selects a row nobody can see.
func TestProjectPicker_ResizeKeepsCursorVisible(t *testing.T) {
	types := make([]string, 0, 20)
	for i := range 20 {
		types = append(types, fmt.Sprintf("p%02d", i))
	}
	m := pickerModel(types...)
	m.width, m.height, m.ready = 120, 60, true
	m = send(m, runes("p"))
	m = send(m, tea.KeyMsg{Type: tea.KeyEnd})

	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if view := next.(Model).View(); !strings.Contains(view, "▸ p19") {
		t.Fatalf("cursor row scrolled out of view after resize\n%s", view)
	}
}
