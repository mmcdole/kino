package media

// ListItems widens a slice of entities without copying their values.
func ListItems[T ListItem](items []T) []ListItem {
	out := make([]ListItem, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

// LibraryItems widens a slice of libraries, pointing into the original slice.
func LibraryItems(libs []Library) []ListItem {
	items := make([]ListItem, len(libs))
	for i := range libs {
		items[i] = &libs[i]
	}
	return items
}
