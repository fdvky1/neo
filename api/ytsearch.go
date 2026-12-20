package api

// YtSearchResult is one video returned by /yt/search.
type YtSearchResult struct {
	Ago          string `json:"ago"`
	Author       string `json:"author"`
	ThumbnailURL string `json:"thumbnailUrl"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	VideoID      string `json:"videoId"`
	Views        string `json:"views"`
}

// YTSearch searches YouTube and returns the matching videos.
func (c *Client) YTSearch(query string) ([]YtSearchResult, error) {
	var res []YtSearchResult
	if err := c.Get("/yt/search", map[string]string{"q": query}, &res); err != nil {
		return nil, err
	}
	return res, nil
}

// --- search result session ---

// SearchSession is the pending search result list for one sender.
type SearchSession struct {
	Results      []YtSearchResult
	DocumentOnly bool
	MessageID    string
}

var searchSessions = newSessionStore[SearchSession]()

// SetSearchSession remembers a sender's search results so their next numeric
// reply can pick a video.
func SetSearchSession(chatID, senderID string, results []YtSearchResult, documentOnly bool, messageID string) {
	setSession(searchSessions, chatID, senderID, SearchSession{
		Results:      results,
		DocumentOnly: documentOnly,
		MessageID:    messageID,
	})
}

// GetSearchSession returns the search results a sender is choosing from.
func GetSearchSession(chatID, senderID string) (SearchSession, bool) {
	return getSession(searchSessions, chatID, senderID)
}

// ClearSearchSession ends the search picker for a sender.
func ClearSearchSession(chatID, senderID string) {
	clearSession(searchSessions, chatID, senderID)
}

// ExpireSearchSession ends the picker when its timeout has passed and it is
// still the message with the given ID, so a stale timer cannot clear a newer
// search list.
func ExpireSearchSession(chatID, senderID, messageID string) bool {
	return expireSession(searchSessions, chatID, senderID, messageID, func(s SearchSession) string {
		return s.MessageID
	})
}
