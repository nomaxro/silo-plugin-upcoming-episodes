// Package tmdb reads the few facts about a requested title that Silo does not
// give: its digital release or next episode, its description and its poster.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The addresses are variables so that a test build can point elsewhere.
var (
	API    = "https://api.themoviedb.org/3"
	Images = "https://image.tmdb.org/t/p/w500"
)

// ErrNotFound means TMDB has no such title.
var ErrNotFound = errors.New("TMDB does not have it")

type Client struct {
	key  string
	http *http.Client
}

// New takes either kind of TMDB key: the short API key or the long read token.
func New(key string) *Client {
	return &Client{key: strings.TrimSpace(key), http: &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Title is a movie or a series as TMDB describes it now.
type Title struct {
	Name, Overview string
	Poster         string // path on the image server
	First          string // a movie's first release anywhere, a series' first air date
	Digital        string // a movie's earliest digital release in any country
	Next           *Episode
	Started        bool // an episode of the series has aired
}

type Episode struct {
	Season int    `json:"season_number"`
	Number int    `json:"episode_number"`
	Name   string `json:"name"`
	Date   string `json:"air_date"`
}

// Check tells whether TMDB accepts the key.
func (c *Client) Check(ctx context.Context) error {
	return c.get(ctx, "/configuration", url.Values{}, nil)
}

func (c *Client) Title(ctx context.Context, mediaType string, id int, language string) (Title, error) {
	kind := "movie"
	q := url.Values{"language": {"ro-RO"}, "append_to_response": {"release_dates"}}
	if mediaType == "series" {
		kind = "tv"
		q.Del("append_to_response")
	}
	if language == "en" {
		q.Set("language", "en-US")
	}
	var raw struct {
		Title    string   `json:"title"`
		Name     string   `json:"name"`
		Overview string   `json:"overview"`
		Poster   string   `json:"poster_path"`
		Release  string   `json:"release_date"`
		FirstAir string   `json:"first_air_date"`
		Next     *Episode `json:"next_episode_to_air"`
		Last     *Episode `json:"last_episode_to_air"`
		Dates    struct {
			Countries []struct {
				Dates []struct {
					Type int    `json:"type"`
					Date string `json:"release_date"`
				} `json:"release_dates"`
			} `json:"results"`
		} `json:"release_dates"`
	}
	path := fmt.Sprintf("/%s/%d", kind, id)
	if err := c.get(ctx, path, q, &raw); err != nil {
		return Title{}, err
	}
	t := Title{Name: raw.Title + raw.Name, Overview: raw.Overview, Poster: raw.Poster, First: raw.Release + raw.FirstAir, Started: raw.Last != nil}
	if raw.Next != nil && raw.Next.Date != "" && raw.Next.Season > 0 && raw.Next.Number > 0 {
		t.Next = raw.Next
	}
	for _, country := range raw.Dates.Countries {
		for _, d := range country.Dates {
			// 4 is TMDB's number for a digital release.
			if d.Type == 4 && len(d.Date) >= 10 && (t.Digital == "" || d.Date[:10] < t.Digital) {
				t.Digital = d.Date[:10]
			}
		}
	}
	if t.Overview == "" && language != "en" {
		var english struct {
			Overview string `json:"overview"`
		}
		if err := c.get(ctx, path, url.Values{"language": {"en-US"}}, &english); err != nil {
			return Title{}, err
		}
		t.Overview = english.Overview
	}
	return t, nil
}

// PosterImage downloads a poster, a JPEG.
func (c *Client) PosterImage(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Images+path, nil)
	if err != nil {
		return nil, errors.New("TMDB gave an unusable poster address")
	}
	data, err := c.do(req, 8<<20)
	if err == nil && !strings.HasPrefix(http.DetectContentType(data), "image/") {
		err = errors.New("TMDB's poster is not an image")
	}
	return data, err
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	token := strings.Count(c.key, ".") == 2
	if !token {
		q.Set("api_key", c.key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, API+path+"?"+q.Encode(), nil)
	if err != nil {
		return errors.New("the TMDB address is unusable")
	}
	if token {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	data, err := c.do(req, 8<<20)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("unexpected answer from TMDB: %w", err)
	}
	return nil
}

func (c *Client) do(req *http.Request, limit int64) ([]byte, error) {
	res, err := c.http.Do(req)
	if err != nil {
		// The full error names the address, which can hold the key.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("TMDB cannot be reached: %w", err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return nil, errors.New("TMDB refused the key (401)")
	case res.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("TMDB answered %d", res.StatusCode)
	case err != nil:
		return nil, fmt.Errorf("TMDB's answer was cut short: %w", err)
	case int64(len(data)) > limit:
		return nil, errors.New("TMDB's answer is too large")
	}
	return data, nil
}
