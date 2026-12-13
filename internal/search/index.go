// Package search matches titles for library search and column filtering.
package search

import (
	"slices"

	"github.com/mmcdole/kino/internal/media"
)

// Index holds pre-tokenized titles for loaded libraries.
type Index struct {
	libraries map[string][]indexedTitle
}

// NewIndex returns an empty index.
func NewIndex() *Index { return &Index{libraries: make(map[string][]indexedTitle)} }

// Entry is one searchable title in the index.
type Entry struct {
	ID        string
	Year      int
	Title     string
	Type      media.Type
	LibraryID string
}

// Result is an entry that matched a query, with match metadata.
type Result struct {
	Entry
	MatchedIndexes []int
}

type indexedTitle struct {
	entry Entry
	title preparedTitle
}

// ReplaceLibrary indexes only the fields used to display and select results.
// Watch progress is read from the catalog when the user opens a result.
func (ix *Index) ReplaceLibrary(id string, items []media.ListItem) {
	titles := make([]indexedTitle, 0, len(items))
	for _, item := range items {
		entry := Entry{LibraryID: id}
		switch v := item.(type) {
		case *media.Item:
			entry.Year, entry.Type = v.Year, v.Type
		case *media.Show:
			entry.Year, entry.Type = v.Year, media.TypeShow
		default:
			continue
		}
		entry.ID, entry.Title = item.GetID(), item.GetTitle()
		titles = append(titles, indexedTitle{entry: entry, title: prepareTitle(entry.Title)})
	}
	ix.libraries[id] = titles
}

// Search matches query against the given libraries, best match first.
func (ix *Index) Search(query string, libraries []media.Library) []Result {
	q := prepareQuery(query)
	if len(q.tokens) == 0 {
		return nil
	}
	type hit struct {
		entry *Entry
		match Match
	}
	var hits []hit
	scanIdx := 0
	for _, lib := range libraries {
		titles := ix.libraries[lib.ID]
		for i := range titles {
			if m, ok := matchPrepared(titles[i].title, q, scanIdx); ok {
				hits = append(hits, hit{entry: &titles[i].entry, match: m})
			}
			scanIdx++
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		return compareMatches(a.match, b.match)
	})
	results := make([]Result, len(hits))
	for i, h := range hits {
		results[i] = Result{Entry: *h.entry, MatchedIndexes: h.match.MatchedIndexes}
	}
	return results
}
