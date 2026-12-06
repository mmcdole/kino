package jellyfin

// authResponse represents the response from Jellyfin's AuthenticateByName endpoint.
type authResponse struct {
	User        user   `json:"User"`
	AccessToken string `json:"AccessToken"`
}

// user represents a Jellyfin user.
type user struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

// systemInfo represents the public system info from Jellyfin.
type systemInfo struct {
	ProductName string `json:"ProductName"`
}

// itemsResponse represents a paginated list of items from Jellyfin.
type itemsResponse struct {
	Items            []baseItem `json:"Items"`
	TotalRecordCount int        `json:"TotalRecordCount"`
}

// baseItem is Jellyfin's BaseItemDto: a movie, show, season, episode, etc.
type baseItem struct {
	ID                 string        `json:"Id"`
	Name               string        `json:"Name"`
	SortName           string        `json:"SortName"`
	Overview           string        `json:"Overview"`
	Type               string        `json:"Type"`
	CollectionType     string        `json:"CollectionType,omitempty"`
	DateCreated        string        `json:"DateCreated,omitempty"`
	DateLastMediaAdded string        `json:"DateLastMediaAdded,omitempty"`
	ProductionYear     int           `json:"ProductionYear,omitempty"`
	RunTimeTicks       int64         `json:"RunTimeTicks,omitempty"`
	CommunityRating    float64       `json:"CommunityRating,omitempty"`
	OfficialRating     string        `json:"OfficialRating,omitempty"`
	ParentID           string        `json:"ParentId,omitempty"`
	SeriesID           string        `json:"SeriesId,omitempty"`
	SeriesName         string        `json:"SeriesName,omitempty"`
	SeasonID           string        `json:"SeasonId,omitempty"`
	ParentIndexNumber  int           `json:"ParentIndexNumber,omitempty"`
	IndexNumber        int           `json:"IndexNumber,omitempty"`
	ChildCount         int           `json:"ChildCount,omitempty"`
	RecursiveItemCount int           `json:"RecursiveItemCount,omitempty"`
	PlaylistItemID     string        `json:"PlaylistItemId,omitempty"`
	UserData           *userData     `json:"UserData,omitempty"`
	MediaSources       []mediaSource `json:"MediaSources,omitempty"`
	Container          string        `json:"Container,omitempty"`
	MediaStreams       []mediaStream `json:"MediaStreams,omitempty"`
}

// userData contains user-specific data for an item (watch status, progress).
type userData struct {
	PlaybackPositionTicks int64 `json:"PlaybackPositionTicks"`
	Played                bool  `json:"Played"`
	UnplayedItemCount     int   `json:"UnplayedItemCount,omitempty"`
}

// mediaSource represents a media source (file) for an item.
type mediaSource struct {
	Container    string        `json:"Container"`
	Size         int64         `json:"Size"`
	MediaStreams []mediaStream `json:"MediaStreams,omitempty"`
}

// mediaStream represents a video, audio, or subtitle stream.
type mediaStream struct {
	Codec    string `json:"Codec"`
	Type     string `json:"Type"` // "Video", "Audio", "Subtitle"
	Height   int    `json:"Height,omitempty"`
	Width    int    `json:"Width,omitempty"`
	BitRate  int    `json:"BitRate,omitempty"`
	Channels int    `json:"Channels,omitempty"`
}

// playbackInfoResponse contains playback information for an item.
type playbackInfoResponse struct {
	MediaSources []mediaSource `json:"MediaSources"`
}
