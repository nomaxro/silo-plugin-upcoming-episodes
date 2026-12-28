// Package silo is a small client for the parts of Silo's native API v2 the
// plugin needs, signed in with an API key.
package silo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxBody = 32 << 20

// ErrNotFound is a 404 answer.
var ErrNotFound = errors.New("not found")

type Client struct {
	base, key, profile string
	http               *http.Client
}

// New checks the address and the key's shape. profile may be empty until
// PrimaryProfile is known; see SetProfile.
func New(serverURL, key, profile string) (*Client, error) {
	u, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("the Silo address must look like http://127.0.0.1:8080")
	}
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "sa_") || strings.ContainsAny(key, " \t\r\n") {
		return nil, errors.New("the API key must be a Silo key, which starts with sa_")
	}
	return &Client{
		base: u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/") + "/api/v2", key: key, profile: strings.TrimSpace(profile),
		http: &http.Client{
			Timeout: 60 * time.Second,
			// The key goes to the configured server only.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) SetProfile(id string) { c.profile = id }
func (c *Client) Profile() string      { return c.profile }

// maxWait bounds one pause Silo asks for.
const maxWait = 2 * time.Minute

// call sends one request. Silo limits how many a key may send: a 429 answer
// means it did nothing, so call waits as long as it says and asks again.
func (c *Client) call(ctx context.Context, method, path string, withProfile bool, in, out any) error {
	for attempt := 1; ; attempt++ {
		wait, err := c.once(ctx, method, path, withProfile, in, out)
		if wait == 0 || attempt == 5 {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(wait):
		}
	}
}

// once returns a wait with its error when the request may be sent again.
func (c *Client) once(ctx context.Context, method, path string, withProfile bool, in, out any) (time.Duration, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withProfile {
		req.Header.Set("X-Profile-Id", c.profile)
	}
	name, _, _ := strings.Cut(path, "?")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if len(data) > maxBody {
		return 0, fmt.Errorf("%s: the answer is too large", name)
	}
	if res.StatusCode == http.StatusTooManyRequests {
		seconds, _ := strconv.Atoi(res.Header.Get("Retry-After"))
		return min(max(time.Duration(seconds)*time.Second, time.Second), maxWait), fmt.Errorf("%s: Silo asks for fewer requests (429)", name)
	}
	switch {
	case res.StatusCode == http.StatusNotFound:
		return 0, fmt.Errorf("%s: %w", name, ErrNotFound)
	case res.StatusCode == http.StatusUnauthorized:
		return 0, fmt.Errorf("%s: Silo refused the API key (401)", name)
	case res.StatusCode == http.StatusForbidden:
		return 0, fmt.Errorf("%s: the API key may not do this (403); use an unscoped key of an administrator account", name)
	case res.StatusCode < 200 || res.StatusCode > 299:
		return 0, fmt.Errorf("%s: Silo answered %d", name, res.StatusCode)
	}
	if out == nil {
		return 0, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return 0, fmt.Errorf("%s: unexpected answer: %w", name, err)
	}
	return 0, nil
}

type Library struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Enabled bool     `json:"enabled"`
	Paths   []string `json:"paths"`
	// How Silo describes what the library holds.
	Language      string `json:"metadata_language"`
	AutoTranslate bool   `json:"auto_translate_metadata"`
	EpisodeOrder  string `json:"episode_order_provider"`
}

func (c *Client) Libraries(ctx context.Context) ([]Library, error) {
	var out struct {
		Items []Library `json:"items"`
	}
	return out.Items, c.call(ctx, http.MethodGet, "/libraries", false, nil, &out)
}

// SetLibraryPaths replaces the paths of a library. Silo then rescans it.
func (c *Client) SetLibraryPaths(ctx context.Context, id string, paths []string) error {
	return c.call(ctx, http.MethodPatch, "/libraries/"+url.PathEscape(id), false, map[string][]string{"paths": paths}, nil)
}

// providerChain names a library's metadata sources, with only the fields Silo
// takes back.
type providerChain struct {
	Levels []providerLevel `json:"levels"`
}

type providerLevel struct {
	Level   string `json:"content_level"`
	Entries []struct {
		Plugin     string `json:"plugin_installation_id"`
		Capability string `json:"capability_id"`
		Priority   int    `json:"priority"`
		Enabled    bool   `json:"enabled"`
	} `json:"entries"`
}

// CreateLibrary makes a series library for path that describes its series as
// like does. A series in two libraries is one item in Silo, so different
// languages or sources would pull its titles back and forth.
func (c *Client) CreateLibrary(ctx context.Context, name, path string, like Library) (Library, error) {
	var chain, levels providerChain
	if err := c.call(ctx, http.MethodGet, "/libraries/"+url.PathEscape(like.ID)+"/providers", false, nil, &chain); err != nil {
		return Library{}, err
	}
	for _, level := range chain.Levels {
		if level.Level != "movie" { // a mixed library has it, a series library cannot
			levels.Levels = append(levels.Levels, level)
		}
	}
	body := map[string]any{
		"name": name, "type": "series", "paths": []string{path}, "metadata_language": like.Language,
		"realtime_monitoring": false, "trickplay_enabled": false, "trickplay_generate": false,
		"chapter_thumbnails_enabled": false, "intro_detection_enabled": false,
	}
	if len(levels.Levels) > 0 {
		body["providers"] = levels
	}
	var made Library
	if err := c.call(ctx, http.MethodPost, "/libraries", false, body, &made); err != nil {
		return Library{}, err
	}
	rest := map[string]any{}
	if like.AutoTranslate {
		rest["auto_translate_metadata"] = true
	}
	if like.EpisodeOrder != "" {
		rest["episode_order_provider"] = like.EpisodeOrder
	}
	if len(rest) == 0 {
		return made, nil
	}
	return made, c.call(ctx, http.MethodPatch, "/libraries/"+url.PathEscape(made.ID), false, rest, nil)
}

// DeleteLibrary asks Silo to delete a library, not the files in its folders.
func (c *Client) DeleteLibrary(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/libraries/"+url.PathEscape(id), false, nil, nil)
}

// PrimaryProfile is the account's primary profile, or its first one.
func (c *Client) PrimaryProfile(ctx context.Context) (string, error) {
	var out struct {
		Items []struct {
			ID      string `json:"id"`
			Primary bool   `json:"is_primary"`
		} `json:"items"`
	}
	if err := c.call(ctx, http.MethodGet, "/profiles", false, nil, &out); err != nil {
		return "", err
	}
	for _, p := range out.Items {
		if p.Primary {
			return p.ID, nil
		}
	}
	if len(out.Items) == 0 {
		return "", errors.New("the API key's account has no profile")
	}
	return out.Items[0].ID, nil
}

// Event is one calendar entry.
type Event struct {
	ContentID string `json:"content_id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Episode   string `json:"episode_title"`
	SeriesID  string `json:"series_id"`
	Season    int    `json:"season_number"`
	Number    int    `json:"episode_number"`
	AirDate   string `json:"air_date"`
}

// Calendar reads the episodes airing from start to end, both included, in
// windows of the 31 days Silo allows. An error in any window fails the read,
// so a partial calendar is never taken for the whole one.
func (c *Client) Calendar(ctx context.Context, libraryID string, start, end time.Time) ([]Event, error) {
	seen := map[string]bool{}
	var events []Event
	for from := start; !from.After(end); from = from.AddDate(0, 0, 31) {
		to := from.AddDate(0, 0, 30)
		if to.After(end) {
			to = end
		}
		q := url.Values{"start": {from.Format(time.DateOnly)}, "end": {to.Format(time.DateOnly)}, "filter": {"all"}, "library_id": {libraryID}}
		var out struct {
			Events []struct {
				Items []Event `json:"items"`
			} `json:"events"`
		}
		if err := c.call(ctx, http.MethodGet, "/calendar?"+q.Encode(), true, nil, &out); err != nil {
			return nil, err
		}
		for _, day := range out.Events {
			for _, ev := range day.Items {
				if ev.Type == "episode" && ev.ContentID != "" && !seen[ev.ContentID] {
					seen[ev.ContentID] = true
					events = append(events, ev)
				}
			}
		}
	}
	return events, nil
}

// Series holds the ids a folder name can carry.
type Series struct {
	Title string `json:"title"`
	TVDB  string `json:"tvdb_id"`
	TMDB  string `json:"tmdb_id"`
	IMDB  string `json:"imdb_id"`
}

func (c *Client) Series(ctx context.Context, id string) (Series, error) {
	var out Series
	return out, c.call(ctx, http.MethodGet, "/catalog/items/"+url.PathEscape(id), true, nil, &out)
}

// Files lists the paths of an episode's files. known is false when Silo hides
// a path, so the caller cannot tell whose file it is.
func (c *Client) Files(ctx context.Context, episodeID string) (paths []string, known bool, err error) {
	var out struct {
		Items []struct {
			Path string `json:"file_path"`
		} `json:"items"`
	}
	err = c.call(ctx, http.MethodGet, "/catalog/items/"+url.PathEscape(episodeID)+"/versions", true, nil, &out)
	if errors.Is(err, ErrNotFound) {
		return nil, true, nil // an episode without any file
	}
	if err != nil {
		return nil, false, err
	}
	for _, item := range out.Items {
		if item.Path == "" {
			return nil, false, nil
		}
		paths = append(paths, item.Path)
	}
	return paths, true, nil
}

// Scan asks for a scan of a folder, which must exist, or with an empty path of
// the whole library.
func (c *Client) Scan(ctx context.Context, libraryID, path string) error {
	body := map[string]string{"library_id": libraryID}
	if path != "" {
		body["path"] = path
	}
	return c.call(ctx, http.MethodPost, "/scan", false, body, nil)
}

// Request is a title someone asked for.
type Request struct {
	MediaType string `json:"media_type"` // movie or series
	TMDB      int    `json:"tmdb_id"`
	TVDB      int    `json:"tvdb_id"`
	Title     string `json:"title"`
	Seasons   []int  `json:"seasons"`            // empty: all of them
	ContentID string `json:"library_content_id"` // set once the title is in a library
}

// Requests lists one view of the request queue: needs_approval, in_progress
// (approved, queued or downloading) or failed.
func (c *Client) Requests(ctx context.Context, view string) ([]Request, error) {
	var all []Request
	for cursor := ""; ; {
		q := url.Values{"view": {view}, "limit": {"50"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var out struct {
			Items []Request `json:"items"`
			Page  struct {
				Next string `json:"next_cursor"`
			} `json:"page"`
		}
		if err := c.call(ctx, http.MethodGet, "/admin/requests?"+q.Encode(), false, nil, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Items...)
		if out.Page.Next == "" {
			return all, nil
		}
		if out.Page.Next == cursor {
			return nil, errors.New("/admin/requests: the list does not end")
		}
		cursor = out.Page.Next
	}
}

// CreateLocalLibrary makes a library for movies and series that Silo describes
// only from the .nfo files next to them. No online source may touch it: one
// would give a title its real id, and Silo would then take the request for it
// as fulfilled.
func (c *Client) CreateLocalLibrary(ctx context.Context, name, path, language string) error {
	var defaults, chain providerChain
	if err := c.call(ctx, http.MethodGet, "/libraries/provider-defaults?library_type=mixed", false, nil, &defaults); err != nil {
		return err
	}
	for _, level := range defaults.Levels {
		kept := level.Entries[:0:0]
		for _, entry := range level.Entries {
			if entry.Capability == "nfo" {
				entry.Enabled = true
				kept = append(kept, entry)
			}
		}
		switch level.Level {
		case "movie", "series", "season", "episode":
			if len(kept) == 0 {
				return errors.New("this Silo has no reader for .nfo files, which requested titles need")
			}
			level.Entries = kept
			chain.Levels = append(chain.Levels, level)
		}
	}
	if len(chain.Levels) != 4 {
		return errors.New("Silo did not list its metadata sources for movies and series")
	}
	return c.call(ctx, http.MethodPost, "/libraries", false, map[string]any{
		"name": name, "type": "mixed", "paths": []string{path}, "metadata_language": language, "providers": chain,
		"realtime_monitoring": false, "trickplay_enabled": false, "trickplay_generate": false,
		"chapter_thumbnails_enabled": false, "intro_detection_enabled": false,
	}, nil)
}
