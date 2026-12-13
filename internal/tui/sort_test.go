package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mmcdole/kino/internal/media"
)

func TestSortModalSelection(t *testing.T) {
	var m sortModal
	m.open(movieSortOptions(), sortTitle, sortAsc)
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if action, choice := m.update(enter); action != outcomeSubmit || choice != (sortSelection{sortTitle, sortDesc}) {
		t.Fatalf("enter on active title sort: %v %+v", action, choice)
	}
	m.update(tea.KeyMsg{Type: tea.KeyDown})
	if action, choice := m.update(enter); action != outcomeSubmit || choice != (sortSelection{sortDateAdded, sortDesc}) {
		t.Fatalf("enter on date added: %v %+v", action, choice)
	}
	if action, _ := m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("h")}); action != outcomeCancel {
		t.Fatal("h should cancel the sort menu")
	}
}

func TestCompareItems(t *testing.T) {
	movie := &media.Item{Title: "The Arrival", SortTitle: "arrival", Year: 1996}
	show := &media.Show{Title: "Fargo", Year: 2014}
	if compareItems(sortTitle, movie, show) >= 0 || compareItems(sortReleased, movie, show) >= 0 {
		t.Fatal("mixed titles should sort by case-insensitive sort title or release year")
	}
	first := &media.Item{SeasonNum: 1, EpisodeNum: 9}
	next := &media.Item{SeasonNum: 2, EpisodeNum: 1}
	if compareItems(sortEpisodeNum, first, next) >= 0 {
		t.Fatal("episode order must compare seasons first")
	}
}
