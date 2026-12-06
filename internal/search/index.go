package search

import (
	"cmp"
	"slices"

	"github.com/mmcdole/kino/internal/media"
)

// Entry is one searchable title in the index.
type Entry struct {
	Item      media.ListItem // *Item or *Show
	Title     string
	Type      media.Type
	LibraryID string
}

// Result is an entry that matched a query, with match metadata.
type Result struct {
	Entry
	MatchedIndexes []int
}

type indexedLibrary struct {
	revision uint64
	items    []Entry
	titles   []preparedTitle
}

// Index holds pre-tokenized titles for loaded libraries.
type Index struct {
	libraries map[string]indexedLibrary
}

// NewIndex returns an empty index.
func NewIndex() *Index { return &Index{libraries: make(map[string]indexedLibrary)} }

// ReplaceLibrary indexes a library's items unless a newer revision is already
// indexed.
func (ix *Index) ReplaceLibrary(id string, revision uint64, items []media.ListItem) {
	if old, exists := ix.libraries[id]; exists && old.revision >= revision {
		return
	}
	entry := indexedLibrary{
		revision: revision,
		items:    make([]Entry, 0, len(items)),
		titles:   make([]preparedTitle, 0, len(items)),
	}
	for _, item := range items {
		var kind media.Type
		switch v := item.(type) {
		case *media.Item:
			kind = v.Type
		case *media.Show:
			kind = media.TypeShow
		default:
			continue
		}
		title := item.GetTitle()
		entry.items = append(entry.items, Entry{Item: item, Title: title, Type: kind, LibraryID: id})
		entry.titles = append(entry.titles, prepareTitle(title))
	}
	ix.libraries[id] = entry
}

// Search matches query against the given libraries, best match first.
func (ix *Index) Search(query string, libraries []media.Library) []Result {
	q := prepareQuery(query)
	if len(q.tokens) == 0 {
		return nil
	}
	type hit struct {
		entry   Entry
		indexes []int
		score   int
		runeLen int
		scanIdx int
	}
	var hits []hit
	scanIdx := 0
	for _, lib := range libraries {
		entry := ix.libraries[lib.ID]
		for i := range entry.titles {
			if m, ok := matchPrepared(entry.titles[i], q, scanIdx); ok {
				hits = append(hits, hit{
					entry:   entry.items[i],
					indexes: m.MatchedIndexes,
					score:   m.score,
					runeLen: len(entry.titles[i].runes),
					scanIdx: scanIdx,
				})
			}
			scanIdx++
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		return cmp.Or(
			cmp.Compare(a.score, b.score),
			cmp.Compare(a.runeLen, b.runeLen),
			cmp.Compare(a.scanIdx, b.scanIdx),
		)
	})
	results := make([]Result, len(hits))
	for i, h := range hits {
		results[i] = Result{
			Entry:          h.entry,
			MatchedIndexes: h.indexes,
		}
	}
	return results
}
