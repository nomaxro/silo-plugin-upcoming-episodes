package placeholder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/tmdb"
)

type fakeTitles struct {
	titles  map[int]tmdb.Title
	err     error
	posters int
}

func (f *fakeTitles) Title(_ context.Context, _ string, id int, _ string) (tmdb.Title, error) {
	return f.titles[id], f.err
}
func (f *fakeTitles) PosterImage(context.Context, string) ([]byte, error) {
	f.posters++
	return []byte("jpeg"), nil
}

const (
	movieDir  = "Glass & Meridian (2026)"
	seriesDir = "Salt Line (2027)"
)

func soonSetup(t *testing.T) (*Syncer, *fakeAPI, *fakeTitles) {
	s, api := setup(t)
	api.events = nil
	api.requests = map[string][]silo.Request{
		"needs_approval": {{MediaType: "movie", TMDB: 9, Title: "Not approved"}},
		"failed":         {{MediaType: "movie", TMDB: 8, Title: "Failed"}},
		"in_progress": {
			{MediaType: "movie", TMDB: 1, Title: "Glass & Meridian"},
			{MediaType: "movie", TMDB: 1, Title: "Glass & Meridian"}, // a second person
			{MediaType: "series", TMDB: 2, Title: "Salt Line"},
			{MediaType: "movie", TMDB: 3, Title: "Arrived", ContentID: "movie-tmdb-3"},
		}}
	titles := &fakeTitles{titles: map[int]tmdb.Title{
		1: {Name: "Glass & Meridian", Overview: "O poveste.", Poster: "/a.jpg", First: "2026-11-20", Digital: "2027-03-12"},
		2: {Name: "Salt Line", First: "2027-02-09", Next: &tmdb.Episode{Season: 1, Number: 1, Name: "Pilot", Date: "2027-02-09"}},
	}}
	s.Titles, s.Set.Requested = titles, true
	return s, api, titles
}

func soonFiles(s *Syncer) string {
	var out []string
	filepath.WalkDir(s.soonDir(), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ledgerName {
			rel, _ := filepath.Rel(s.soonDir(), p)
			out = append(out, rel)
		}
		return nil
	})
	return strings.Join(out, "|")
}

func readSoon(t *testing.T, s *Syncer, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.soonDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const (
	movieFiles  = movieDir + "/" + movieDir + ".mp4|" + movieDir + "/movie.nfo|" + movieDir + "/poster.jpg"
	seriesFiles = seriesDir + "/Season 01/Salt Line - S01E01.mp4|" + seriesDir + "/Season 01/Salt Line - S01E01.nfo|" + seriesDir + "/tvshow.nfo"
)

func TestSoonShowsOnlyApprovedAndMissing(t *testing.T) {
	s, api, titles := soonSetup(t)
	run(t, s)
	want(t, "files", soonFiles(s), movieFiles+"|"+seriesFiles)
	want(t, "library", api.libraries[1].Paths, []string{s.soonDir()})
	about := readSoon(t, s, movieDir+"/movie.nfo")
	for _, part := range []string{"Glass &amp; Meridian", "Lansare digitală: 12 martie 2027", "<premiered>2027-03-12<", "<year>2026<", "O poveste."} {
		if !strings.Contains(about, part) {
			t.Fatalf("%q is not in %s", part, about)
		}
	}
	// An id would make Silo take the request as fulfilled.
	for _, name := range strings.Split(soonFiles(s), "|") {
		if text := strings.ToLower(name + readSoon(t, s, name)); strings.Contains(text, "tmdb") || strings.Contains(text, "uniqueid") {
			t.Fatalf("%s carries an id", name)
		}
	}
	run(t, s)
	want(t, "unchanged", len(api.scans)+titles.posters, 1)
}

func TestSoonGoesWhenItArrivesOrIsCancelled(t *testing.T) {
	s, api, _ := soonSetup(t)
	run(t, s)
	api.requests["in_progress"][0].ContentID, api.requests["in_progress"][1].ContentID = "movie-tmdb-1", "movie-tmdb-1"
	run(t, s)
	want(t, "arrived", soonFiles(s), seriesFiles)
	want(t, "scan", api.scans, []string{filepath.Join(s.soonDir(), movieDir)})
	api.requests["in_progress"] = nil
	run(t, s)
	want(t, "cancelled", soonFiles(s), "")
	run(t, s)
	if left, _ := os.ReadDir(s.soonDir()); len(left) != 1 {
		t.Fatalf("folders stay: %v", left)
	}
}

func TestSoonFollowsNewDates(t *testing.T) {
	s, _, titles := soonSetup(t)
	run(t, s)
	movie, series := titles.titles[1], titles.titles[2]
	movie.Digital = "2027-01-05" // past
	series.Next = &tmdb.Episode{Season: 1, Number: 2, Date: "2027-02-16"}
	titles.titles[1], titles.titles[2] = movie, series
	run(t, s)
	want(t, "video", readSoon(t, s, movieDir+"/"+movieDir+".mp4"), "Glass & Meridian\nDisponibil digital din 5 ianuarie 2027, se așteaptă descărcarea\n")
	want(t, "episode", soonFiles(s), movieFiles+"|"+strings.ReplaceAll(seriesFiles, "S01E01", "S01E02"))
	want(t, "posters", titles.posters, 1)
	movie.Digital = ""
	titles.titles[1] = movie
	run(t, s)
	want(t, "no date", readSoon(t, s, movieDir+"/"+movieDir+".mp4"), "Glass & Meridian\nData lansării digitale nu este anunțată\n")
}

func TestSoonErrorsDeleteNothing(t *testing.T) {
	s, api, titles := soonSetup(t)
	run(t, s)
	titles.err = errors.New("down")
	if _, err := s.Run(context.Background()); err == nil {
		t.Fatal("no error")
	}
	titles.err, api.requestErr = nil, errors.New("down")
	if _, err := s.Run(context.Background()); err == nil {
		t.Fatal("no error")
	}
	api.requestErr, s.Titles = nil, nil // the key was taken out
	run(t, s)
	want(t, "files", soonFiles(s), movieFiles+"|"+seriesFiles)
}

func TestSoonSameNameAndForeignFiles(t *testing.T) {
	s, api, titles := soonSetup(t)
	titles.titles[4] = tmdb.Title{Name: "Glass & Meridian", First: "2026-01-01"}
	api.requests["in_progress"] = append(api.requests["in_progress"], silo.Request{MediaType: "movie", TMDB: 4})
	run(t, s)
	if !strings.Contains(soonFiles(s), movieDir+" - 2/movie.nfo") {
		t.Fatal(soonFiles(s))
	}
	video := filepath.Join(s.soonDir(), movieDir, movieDir+".mp4")
	os.WriteFile(video, []byte("a real film"), 0o644)
	api.requests["in_progress"] = nil
	run(t, s)
	want(t, "foreign", soonFiles(s), movieDir+"/"+movieDir+".mp4")
}

func TestSoonOffAndDryRun(t *testing.T) {
	s, api, titles := soonSetup(t)
	s.Set.DryRun = true
	run(t, s)
	want(t, "dry run", len(api.libraries)+titles.posters, 1)
	if _, err := os.Lstat(s.Base); err == nil {
		t.Fatal("a dry run wrote")
	}
	s.Set.DryRun = false
	run(t, s)
	s.Set.Requested = false
	run(t, s)
	want(t, "off", len(api.libraries), 1)
	s.Set.Requested = true
	run(t, s)
	s.Set.RemoveAll = true
	run(t, s)
	want(t, "removed", len(api.libraries), 1)
	if _, err := os.Lstat(s.Base); err == nil {
		t.Fatal("the folder stays")
	}
}

func TestRequestedSeasonLosesItsPlaceholderBeforeItAirs(t *testing.T) {
	for _, view := range []string{"needs_approval", "in_progress", "failed"} {
		s, api := setup(t) // e7 airs on the 12th
		run(t, s)
		api.requests = map[string][]silo.Request{view: {{MediaType: "series", TVDB: 42, Seasons: []int{1}}}}
		s.Now = func() time.Time { return time.Date(2027, 1, 11, 9, 0, 0, 0, time.Local) }
		run(t, s)
		want(t, "another season", exists(s, file7), true)
		api.requests[view][0].Seasons = []int{2}
		s.Now = func() time.Time { return time.Date(2027, 1, 10, 9, 0, 0, 0, time.Local) }
		run(t, s)
		want(t, "two days before", exists(s, file7), true)
		s.Now = func() time.Time { return time.Date(2027, 1, 11, 9, 0, 0, 0, time.Local) }
		run(t, s)
		want(t, "the day before", exists(s, file7), false)
		run(t, s)
		want(t, "stays away", exists(s, file7), false)
	}
}
