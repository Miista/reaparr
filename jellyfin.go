package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/rs/zerolog"
)

// jellyfinClient polls Jellyfin for played items. Auto-discovers users via /Users; which of them count is decided
// by the jellyfin_users setting (see sweeper.currentlyPlayedItems). Any one
// counted account's played state is sufficient.
type jellyfinClient struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	log        zerolog.Logger
}

type jellyfinUser struct {
	ID   string `json:"Id"`
	Name string `json:"Name"`
}

type jellyfinItem struct {
	ID         string `json:"Id"`
	Name       string `json:"Name"`
	Type       string `json:"Type"` // "Movie" or "Episode"
	SeriesID   string `json:"SeriesId"`
	SeriesName string `json:"SeriesName"`
	// For episodes: season number, episode number, and (for a multi-episode
	// file) the last episode number it covers. Used to match Jellyfin's
	// played episodes against Sonarr's episode list for a season.
	ParentIndexNumber *int              `json:"ParentIndexNumber"`
	IndexNumber       *int              `json:"IndexNumber"`
	IndexNumberEnd    *int              `json:"IndexNumberEnd"`
	ProviderIds       jellyfinProviders `json:"ProviderIds"`
	UserData          jellyfinUserData  `json:"UserData"`
}

// jellyfinProviders are the external-database IDs Jellyfin tracks for an
// item. These are the join key back to Radarr/Sonarr: Jellyfin's own
// internal item ID means nothing to Radarr/Sonarr, but TMDB/TVDB IDs are
// shared across all three. A movie's own Tmdb ID is used directly; an
// episode only carries the Tvdb ID of the *episode* itself, not the
// series, so episodes require a follow-up lookup of the series item for
// its Tvdb ID (matching Sonarr, which tracks series-level, not per-episode).
type jellyfinProviders struct {
	Tmdb string `json:"Tmdb"`
	Tvdb string `json:"Tvdb"`
	Imdb string `json:"Imdb"`
}

// jellyfinUserData is one user's state for an item. Played says the title
// was finished (Jellyfin's completion threshold) or marked watched by hand;
// a started-and-abandoned title stays Played=false. LastPlayedDate is when
// that user last played it — set on finishing, on a manual mark-watched,
// and bumped again by a rewatch — and is what the grace period counts
// from. nil when Jellyfin has no date for it.
type jellyfinUserData struct {
	Played         bool       `json:"Played"`
	LastPlayedDate *time.Time `json:"LastPlayedDate"`
}

type jellyfinItemsResponse struct {
	Items []jellyfinItem `json:"Items"`
}

func (c *jellyfinClient) get(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	// The Authorization scheme, not the legacy X-Emby-Token header: newer
	// Jellyfin (12.x) rejects legacy auth by default, while this form has
	// been accepted since 10.x.
	req.Header.Set("Authorization", fmt.Sprintf(`MediaBrowser Token="%s"`, c.apiKey))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("jellyfin request to %s failed: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// users returns every account on the server.
func (c *jellyfinClient) users() ([]jellyfinUser, error) {
	var users []jellyfinUser
	if err := c.get("/Users", &users); err != nil {
		return nil, err
	}
	return users, nil
}

// playedItems returns every movie/episode a given user currently has
// marked played, including ProviderIds for matching back to Radarr/Sonarr.
// This is always live state — Jellyfin flips Played back to false if a
// title is rewatched and abandoned partway, so re-polling every sweep
// (rather than caching a past "watched" observation) is what makes it safe
// to never resurrect a stale/reversed watch state.
func (c *jellyfinClient) playedItems(userID string) ([]jellyfinItem, error) {
	path := fmt.Sprintf(
		"/Users/%s/Items?Recursive=true&IncludeItemTypes=Movie,Episode&Filters=IsPlayed&Fields=SeriesId,ProviderIds",
		userID,
	)
	var resp jellyfinItemsResponse
	if err := c.get(path, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

// seriesTvdbID looks up a series item directly to get its own Tvdb ID — an
// episode's own ProviderIds only carries the episode's Tvdb ID, not the
// series'. Sonarr tracks/deletes at the series level, so this is the ID
// that actually matters for matching.
func (c *jellyfinClient) seriesTvdbID(seriesID string) (string, error) {
	// The /Items query endpoint filtered by Ids, not /Items/{id}: Jellyfin
	// 12.x rejects the single-item path with 400 when called with an API key
	// and no user context.
	path := fmt.Sprintf("/Items?Ids=%s&Fields=ProviderIds", url.QueryEscape(seriesID))
	var resp jellyfinItemsResponse
	if err := c.get(path, &resp); err != nil {
		return "", err
	}
	if len(resp.Items) == 0 {
		return "", fmt.Errorf("jellyfin returned no series with id %s", seriesID)
	}
	return resp.Items[0].ProviderIds.Tvdb, nil
}
