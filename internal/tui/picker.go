package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/sahilm/fuzzy"
)

var (
	dim       = lipgloss.NewStyle().Faint(true)
	bold      = lipgloss.NewStyle().Bold(true)
	underline = lipgloss.NewStyle().Underline(true)
	selected  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
)

type pickItem struct {
	label    string
	detail   string
	disabled bool
}

// picker is a list that narrows as you type.
type picker struct {
	title   string
	items   []pickItem
	input   textinput.Model
	matches []int
	cursor  int
}

func newPicker(title string, items []pickItem) picker {
	input := textinput.New()
	input.Prompt = "Search: "
	input.Placeholder = "type to filter"
	input.Focus()
	pick := picker{title: title, items: items, input: input}
	pick.filter()
	return pick
}

func (pick *picker) filter() {
	targets := make([]string, len(pick.items))
	for index, item := range pick.items {
		targets[index] = item.label + " " + item.detail
	}
	pick.matches = fuzzyFilter(pick.input.Value(), targets)
	pick.cursor = 0
}

// fuzzyFilter returns the indexes of targets that fuzzy-match every word of term, best first.
func fuzzyFilter(term string, targets []string) []int {
	words := strings.Fields(term)
	scores := make(map[int]int, len(targets))
	for index := range targets {
		scores[index] = 0
	}
	for _, word := range words {
		matching := map[int]int{}
		for _, match := range fuzzy.Find(word, targets) {
			if score, kept := scores[match.Index]; kept {
				matching[match.Index] = score + match.Score
			}
		}
		scores = matching
	}
	indexes := make([]int, 0, len(scores))
	for index := range scores {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	sort.SliceStable(indexes, func(first int, second int) bool {
		return scores[indexes[first]] > scores[indexes[second]]
	})
	return indexes
}

func (pick *picker) update(msg tea.Msg) tea.Cmd {
	if key, isKey := msg.(tea.KeyMsg); isKey {
		switch key.String() {
		case "up", "ctrl+p":
			pick.cursor = max(pick.cursor-1, 0)
			return nil
		case "down", "ctrl+n":
			pick.cursor = max(min(pick.cursor+1, len(pick.matches)-1), 0)
			return nil
		}
	}
	before := pick.input.Value()
	var command tea.Cmd
	pick.input, command = pick.input.Update(msg)
	if pick.input.Value() != before {
		pick.filter()
	}
	return command
}

func (pick picker) selectedIndex() (int, bool) {
	if pick.cursor >= len(pick.matches) {
		return 0, false
	}
	index := pick.matches[pick.cursor]
	return index, !pick.items[index].disabled
}

func (pick picker) view(height int) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "%s\n%s\n\n", bold.Render(pick.title), pick.input.View())
	if len(pick.matches) == 0 {
		builder.WriteString(dim.Render("  Nothing matches.") + "\n")
	}
	visible := max(height, 3)
	start := max(min(pick.cursor-visible/2, len(pick.matches)-visible), 0)
	for position := start; position < min(start+visible, len(pick.matches)); position++ {
		item := pick.items[pick.matches[position]]
		line := item.label
		switch {
		case item.disabled:
			line = dim.Render(line)
		case position == pick.cursor:
			line = selected.Render(line)
		}
		marker := "  "
		if position == pick.cursor {
			marker = "> "
		}
		fmt.Fprintf(&builder, "%s%s  %s\n", marker, line, dim.Render(item.detail))
	}
	fmt.Fprintf(&builder, "\n%s", dim.Render(fmt.Sprintf("%d of %d", len(pick.matches), len(pick.items))))
	return builder.String()
}
