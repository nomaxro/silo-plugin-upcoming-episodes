package tmdb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, h http.HandlerFunc) {
	server := httptest.NewServer(h)
	old := API
	API = server.URL
	t.Cleanup(func() { server.Close(); API = old })
}

func TestMovie(t *testing.T) {
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "k" {
			t.Error("no key")
		}
		if r.URL.Query().Get("language") == "en-US" {
			w.Write([]byte(`{"overview":"English"}`))
			return
		}
		w.Write([]byte(`{"title":"Film","overview":"","release_date":"2026-11-20","release_dates":{"results":[
			{"release_dates":[{"type":3,"release_date":"2026-11-20T00:00:00.000Z"},{"type":4,"release_date":"2027-03-20T00:00:00.000Z"}]},
			{"release_dates":[{"type":4,"release_date":"2027-03-12T00:00:00.000Z"},{"type":5,"release_date":"2027-01-01T00:00:00.000Z"}]}]}}`))
	})
	got, err := New("k").Title(context.Background(), "movie", 5, "ro")
	if err != nil || got.Digital != "2027-03-12" || got.Overview != "English" || got.Name != "Film" || got.First != "2026-11-20" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSeriesWithToken(t *testing.T) {
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tv/7" || r.Header.Get("Authorization") != "Bearer a.b.c" || r.URL.Query().Has("api_key") {
			t.Errorf("%s %v", r.URL, r.Header)
		}
		w.Write([]byte(`{"name":"Show","overview":"x","first_air_date":"2027-02-09","next_episode_to_air":{"season_number":1,"episode_number":2,"air_date":"2027-02-16"},"last_episode_to_air":{"season_number":1}}`))
	})
	got, err := New("a.b.c").Title(context.Background(), "series", 7, "en")
	if err != nil || got.Next == nil || got.Next.Number != 2 || !got.Started || got.Digital != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestErrorsNeverShowTheKey(t *testing.T) {
	status := 401
	serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	if err := New("hush").Check(context.Background()); err == nil || strings.Contains(err.Error(), "hush") {
		t.Fatal(err)
	}
	status = 404
	if _, err := New("hush").Title(context.Background(), "movie", 1, "en"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	API = "http://127.0.0.1:1"
	if err := New("hush").Check(context.Background()); err == nil || strings.Contains(err.Error(), "hush") {
		t.Fatal(err)
	}
}
