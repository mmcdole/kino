package plex

// mediaContainer is the root container for Plex API responses.
type mediaContainer struct {
	Size      int            `json:"size"`
	TotalSize int            `json:"totalSize,omitempty"`
	Directory []directory    `json:"Directory,omitempty"`
	Metadata  []metadataItem `json:"Metadata,omitempty"`
}

// directory represents a library section.
type directory struct {
	Key              string `json:"key"`
	Type             string `json:"type"`
	Title            string `json:"title"`
	ContentChangedAt int64  `json:"contentChangedAt,omitempty"`
}

// metadataItem is Plex's Metadata object: a movie, show, season, episode, or playlist.
type metadataItem struct {
	RatingKey            string         `json:"ratingKey"`
	ParentRatingKey      string         `json:"parentRatingKey,omitempty"`
	GrandparentRatingKey string         `json:"grandparentRatingKey,omitempty"`
	Type                 string         `json:"type"`
	Title                string         `json:"title"`
	GrandparentTitle     string         `json:"grandparentTitle,omitempty"`
	ParentTitle          string         `json:"parentTitle,omitempty"`
	ContentRating        string         `json:"contentRating,omitempty"`
	Summary              string         `json:"summary,omitempty"`
	Index                int            `json:"index,omitempty"`
	ParentIndex          int            `json:"parentIndex,omitempty"`
	Rating               float64        `json:"rating,omitempty"`
	AudienceRating       float64        `json:"audienceRating,omitempty"`
	ViewOffset           int            `json:"viewOffset,omitempty"`
	Year                 int            `json:"year,omitempty"`
	Duration             int            `json:"duration,omitempty"`
	AddedAt              int64          `json:"addedAt,omitempty"`
	UpdatedAt            int64          `json:"updatedAt,omitempty"`
	TitleSort            string         `json:"titleSort,omitempty"`
	ViewCount            int            `json:"viewCount,omitempty"`
	ChildCount           int            `json:"childCount,omitempty"`
	LeafCount            int            `json:"leafCount,omitempty"`
	ViewedLeafCount      int            `json:"viewedLeafCount,omitempty"`
	LibrarySectionID     int            `json:"librarySectionID,omitempty"`
	PlaylistItemID       int            `json:"playlistItemID,omitempty"`
	Media                []mediaVersion `json:"Media,omitempty"`
}

// mediaVersion represents video/audio technical metadata for a media item.
type mediaVersion struct {
	Bitrate       int    `json:"bitrate,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	AudioChannels int    `json:"audioChannels,omitempty"`
	AudioCodec    string `json:"audioCodec,omitempty"`
	VideoCodec    string `json:"videoCodec,omitempty"`
	Container     string `json:"container,omitempty"`
	Part          []part `json:"Part,omitempty"`
}

// part represents a media file part.
type part struct {
	Key  string `json:"key"`
	Size int64  `json:"size,omitempty"`
}

// apiResponse wraps the MediaContainer for JSON unmarshaling.
type apiResponse struct {
	MediaContainer mediaContainer `json:"MediaContainer"`
}

// pinResponse represents the response from Plex PIN creation and polling.
type pinResponse struct {
	ID        int    `json:"id"`
	Code      string `json:"code"`
	AuthToken string `json:"authToken,omitempty"`
}
