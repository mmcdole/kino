package catalog

import (
	"encoding/json"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

type listItemWrapper struct {
	Type     string          `json:"type"`
	Item     *media.Item     `json:"item,omitempty"`
	Show     *media.Show     `json:"show,omitempty"`
	Season   *media.Season   `json:"season,omitempty"`
	Library  *media.Library  `json:"library,omitempty"`
	Playlist *media.Playlist `json:"playlist,omitempty"`
}

type storedEntry struct {
	Key       string            `json:"key"`
	Items     []listItemWrapper `json:"items"`
	FetchedAt time.Time         `json:"fetched_at"`
	Version   int64             `json:"version"`
}

func decodeEntry(data []byte) (string, cachedEntry, bool) {
	var raw storedEntry
	if data == nil || json.Unmarshal(data, &raw) != nil {
		return "", cachedEntry{}, false
	}
	return raw.Key, cachedEntry{
		Items:     unwrapListItems(raw.Items),
		FetchedAt: raw.FetchedAt,
		Version:   raw.Version,
	}, true
}

func encodeEntry(key string, e cachedEntry) ([]byte, error) {
	return json.Marshal(storedEntry{
		Key:       key,
		Items:     wrapListItems(e.Items),
		FetchedAt: e.FetchedAt,
		Version:   e.Version,
	})
}

func wrapListItems(items []media.ListItem) []listItemWrapper {
	wrappers := make([]listItemWrapper, len(items))
	for i, item := range items {
		switch v := item.(type) {
		case *media.Item:
			wrappers[i] = listItemWrapper{Type: "item", Item: v}
		case *media.Show:
			wrappers[i] = listItemWrapper{Type: "show", Show: v}
		case *media.Season:
			wrappers[i] = listItemWrapper{Type: "season", Season: v}
		case *media.Library:
			wrappers[i] = listItemWrapper{Type: "library", Library: v}
		case *media.Playlist:
			wrappers[i] = listItemWrapper{Type: "playlist", Playlist: v}
		}
	}
	return wrappers
}

func unwrapListItems(wrappers []listItemWrapper) []media.ListItem {
	items := make([]media.ListItem, 0, len(wrappers))
	for _, w := range wrappers {
		switch w.Type {
		case "item":
			if w.Item != nil {
				items = append(items, w.Item)
			}
		case "show":
			if w.Show != nil {
				items = append(items, w.Show)
			}
		case "season":
			if w.Season != nil {
				items = append(items, w.Season)
			}
		case "library":
			if w.Library != nil {
				items = append(items, w.Library)
			}
		case "playlist":
			if w.Playlist != nil {
				items = append(items, w.Playlist)
			}
		}
	}
	return items
}
