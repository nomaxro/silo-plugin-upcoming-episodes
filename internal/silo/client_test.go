package silo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSignsInAndSplitsTheCalendar(t *testing.T) {
	var windows []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sa_x" || r.Header.Get("X-Profile-Id") != "7" {
			t.Errorf("headers: %v", r.Header)
		}
		windows = append(windows, r.URL.Query().Get("start")+".."+r.URL.Query().Get("end"))
		w.Write([]byte(`{"events":[{"date":"2027-01-12","items":[{"content_id":"e","type":"episode"},{"content_id":"m","type":"movie"}]}]}`))
	}))
	defer srv.Close()
	c, err := New(srv.URL+"/", "sa_x", "7")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	events, err := c.Calendar(context.Background(), "3", start, start.AddDate(0, 0, 37))
	if err != nil || len(events) != 1 {
		t.Fatal(events, err)
	}
	if got := strings.Join(windows, " "); got != "2027-01-01..2027-01-31 2027-02-01..2027-02-07" {
		t.Fatal(got)
	}
}

func TestKeyNeverFollowsARedirectOrShowsInErrors(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("redirect followed") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	c, _ := New(srv.URL, "sa_secret", "")
	_, err := c.Libraries(context.Background())
	if err == nil || strings.Contains(err.Error(), "sa_secret") {
		t.Fatal(err)
	}
}

func TestRejectsBadSettings(t *testing.T) {
	for _, bad := range [][2]string{{"silo:8080", "sa_x"}, {"file:///etc", "sa_x"}, {"http://u:p@h", "sa_x"}, {"http://h", "jwt"}, {"http://h", ""}} {
		if _, err := New(bad[0], bad[1], ""); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestWaitsWhenAskedTo(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"items":[{"id":"3"}]}`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "sa_x", "")
	start := time.Now()
	libraries, err := c.Libraries(context.Background())
	if err != nil || len(libraries) != 1 || calls != 2 || time.Since(start) < time.Second {
		t.Fatal(libraries, err, calls)
	}
	calls = 0
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Libraries(ctx); err == nil || time.Since(start) > 1500*time.Millisecond {
		t.Fatal("a cancelled wait must end at once")
	}
}

func TestCreateLibraryCopiesHowSeriesAreDescribed(t *testing.T) {
	var made, patched map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/libraries/3/providers":
			w.Write([]byte(`{"levels":[{"content_level":"movie","entries":[]},{"content_level":"series","entries":[{"plugin_installation_id":"9","capability_id":"tvdb","provider_slug":"tvdb","priority":1,"enabled":true,"local":false}]}]}`))
		case "POST /api/v2/libraries":
			json.NewDecoder(r.Body).Decode(&made)
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{"id":"8"}`))
		case "PATCH /api/v2/libraries/8":
			json.NewDecoder(r.Body).Decode(&patched)
			w.Write([]byte(`{}`))
		default:
			t.Error(r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "sa_x", "")
	if _, err := c.CreateLibrary(context.Background(), "Up", "/x", Library{ID: "3", Language: "ro", EpisodeOrder: "tvdb"}); err != nil {
		t.Fatal(err)
	}
	providers, _ := json.Marshal(made["providers"])
	if made["metadata_language"] != "ro" || made["type"] != "series" || patched["episode_order_provider"] != "tvdb" ||
		string(providers) != `{"levels":[{"content_level":"series","entries":[{"capability_id":"tvdb","enabled":true,"plugin_installation_id":"9","priority":1}]}]}` {
		t.Fatal(made, patched, string(providers))
	}
}
