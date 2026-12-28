package placeholder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/video"
)

type fakeAPI struct {
	folder      string
	events      []silo.Event
	files       map[string][]string
	hidden      bool
	calendarErr error
	scanErr     error
	series      silo.Series
	scans       []string
	profile     string
	libraries   []silo.Library
}

func (f *fakeAPI) Libraries(context.Context) ([]silo.Library, error) { return f.libraries, nil }
func (f *fakeAPI) PrimaryProfile(context.Context) (string, error)    { return "1", nil }
func (f *fakeAPI) SetProfile(id string)                              { f.profile = id }
func (f *fakeAPI) Profile() string                                   { return f.profile }
func (f *fakeAPI) Calendar(context.Context, string, time.Time, time.Time) ([]silo.Event, error) {
	return f.events, f.calendarErr
}
func (f *fakeAPI) Series(context.Context, string) (silo.Series, error) { return f.series, nil }
func (f *fakeAPI) Files(_ context.Context, id string) ([]string, bool, error) {
	return f.files[id], !f.hidden, nil
}
func (f *fakeAPI) Scan(_ context.Context, _ string, path string) error {
	f.scans = append(f.scans, path)
	if _, err := os.Stat(path); err != nil { // as Silo does
		return errors.New("400 Path does not exist")
	}
	return f.scanErr
}

const file7 = "Dark Harbor {tvdb-42}/Season 02/Dark Harbor - S02E07.mp4"

func ep(id string, n int, date string) silo.Event {
	return silo.Event{ContentID: id, Type: "episode", Title: "Dark Harbor", SeriesID: "s", Season: 2, Number: n, AirDate: date}
}

func setup(t *testing.T) (*Syncer, *fakeAPI) {
	dir := t.TempDir()
	api := &fakeAPI{folder: dir, files: map[string][]string{}, series: silo.Series{TVDB: "42"},
		libraries: []silo.Library{{ID: "3", Name: "TV", Type: "series", Paths: []string{"/mnt/media/tv", dir}}},
		events:    []silo.Event{ep("e6", 6, "2027-01-09"), ep("e7", 7, "2027-01-12")}}
	return &Syncer{API: api, Set: Settings{Folder: dir, Language: "ro", DaysAhead: 30, KeepDays: 7},
		Now: func() time.Time { return time.Date(2027, 1, 10, 9, 0, 0, 0, time.Local) },
		Encode: func(_ context.Context, c video.Card) ([]byte, error) {
			return []byte(c.Episode + video.ReleaseText(c.Date, c.Language)), nil
		}}, api
}

func run(t *testing.T, s *Syncer) Report {
	t.Helper()
	r, err := s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func want(t *testing.T, what string, got, expected any) {
	t.Helper()
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("%s: got %q, want %q", what, got, expected)
	}
}

func exists(s *Syncer, name string) bool {
	_, err := os.Lstat(filepath.Join(s.Set.Folder, name))
	return err == nil
}

func TestCreatesOnlyUpcomingOnceAndScans(t *testing.T) {
	s, api := setup(t)
	want(t, "created", run(t, s).Created, []string{file7}) // e6 aired yesterday
	want(t, "scan", api.scans, []string{filepath.Join(s.Set.Folder, "Dark Harbor {tvdb-42}")})
	r := run(t, s)
	if len(r.Created)+len(r.Refreshed)+len(r.Removed) != 0 || len(api.scans) != 1 {
		t.Fatalf("a second run changed something: %+v", r)
	}
}

func TestRemovedWhenRealFileArrives(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.files["e7"] = []string{filepath.Join(s.Set.Folder, file7)}
	want(t, "own file is not a real one", len(run(t, s).Removed), 0)
	api.files["e7"] = append(api.files["e7"], "/mnt/media/tv/Dark Harbor/S02E07.mkv")
	want(t, "removed", run(t, s).Removed, []string{file7})
	want(t, "both changes scanned", len(api.scans), 2)
	if exists(s, "Dark Harbor {tvdb-42}/Season 02") || !exists(s, "Dark Harbor {tvdb-42}") {
		t.Fatal("the season folder goes at once, the series folder after its scan")
	}
	run(t, s)
	if exists(s, "Dark Harbor {tvdb-42}") || len(api.scans) != 2 {
		t.Fatal("the empty series folder stays")
	}
}

func TestKeptAfterReleaseThenExpires(t *testing.T) {
	s, _ := setup(t)
	run(t, s)
	s.Now = func() time.Time { return time.Date(2027, 1, 19, 9, 0, 0, 0, time.Local) }
	want(t, "seven days later", len(run(t, s).Removed), 0)
	s.Now = func() time.Time { return time.Date(2027, 1, 20, 9, 0, 0, 0, time.Local) }
	s.API.(*fakeAPI).events = nil
	want(t, "eight days later", run(t, s).Removed, []string{file7})
}

func TestNewDateRedraws(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.events[1].AirDate = "2027-01-19"
	want(t, "refreshed", run(t, s).Refreshed, []string{file7})
	data, _ := os.ReadFile(filepath.Join(s.Set.Folder, file7))
	want(t, "card", string(data), "S02E07Se lansează pe 19 ianuarie 2027")
}

func TestErrorsAndEmptyCalendarDeleteNothing(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.calendarErr = errors.New("down")
	if _, err := s.Run(context.Background()); err == nil || !exists(s, file7) {
		t.Fatal("a failed calendar must stop the run and keep the files")
	}
	api.calendarErr, api.events = nil, nil
	want(t, "empty calendar", len(run(t, s).Removed), 0)
	api.events, api.hidden = []silo.Event{ep("e7", 7, "2027-01-12")}, true
	if _, err := s.Run(context.Background()); err == nil || !exists(s, file7) {
		t.Fatal("hidden paths must stop the run")
	}
}

func TestDroppedEpisodeIsRemoved(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	api.events = []silo.Event{ep("e8", 8, "2027-01-15")}
	want(t, "removed", run(t, s).Removed, []string{file7})
}

func TestForeignFilesAreNeverTouched(t *testing.T) {
	s, api := setup(t)
	run(t, s)
	full := filepath.Join(s.Set.Folder, file7)
	os.WriteFile(full, []byte("a real film"), 0o644)
	api.events[1].AirDate = "2027-01-19"
	run(t, s)
	api.files["e7"] = []string{"/mnt/media/tv/x.mkv"}
	run(t, s)
	data, _ := os.ReadFile(full)
	want(t, "replaced file", string(data), "a real film")

	s, _ = setup(t)
	full = filepath.Join(s.Set.Folder, file7)
	os.MkdirAll(filepath.Dir(full), 0o755)
	os.WriteFile(full, []byte("mine"), 0o644)
	want(t, "created over a file", len(run(t, s).Created), 0)
	data, _ = os.ReadFile(full)
	want(t, "existing file", string(data), "mine")
}

func TestSymlinkOutOfFolderIsRefused(t *testing.T) {
	s, _ := setup(t)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(s.Set.Folder, "Dark Harbor {tvdb-42}"))
	s.Run(context.Background())
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal("wrote outside the placeholder folder")
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	s, api := setup(t)
	s.Set.DryRun = true
	want(t, "created", run(t, s).Created, []string{file7})
	left, _ := os.ReadDir(s.Set.Folder)
	if len(left) != 0 || len(api.scans) != 0 {
		t.Fatal("a dry run wrote or scanned")
	}
}

func TestFailedScanIsRetried(t *testing.T) {
	s, api := setup(t)
	api.scanErr = errors.New("busy")
	if _, err := s.Run(context.Background()); err == nil {
		t.Fatal("the scan error was lost")
	}
	api.scanErr = nil
	run(t, s)
	want(t, "scans", len(api.scans), 2)
	run(t, s)
	want(t, "scans after success", len(api.scans), 2)
}

func TestFolderMustBeItsOwnLibraryPath(t *testing.T) {
	s, api := setup(t)
	for name, paths := range map[string][]string{"not a path of the library": {"/mnt/media/tv"}, "overlap": {s.Set.Folder, filepath.Dir(s.Set.Folder)}} {
		api.libraries[0].Paths = paths
		if _, err := s.Run(context.Background()); err == nil {
			t.Fatal(name + " was accepted")
		}
	}
}

func TestSeriesWithoutIDIsSkipped(t *testing.T) {
	s, api := setup(t)
	api.series = silo.Series{TVDB: "../x"}
	r := run(t, s)
	if len(r.Created) != 0 || len(r.Notes) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestNames(t *testing.T) {
	want(t, "slashes", safeName("../a/b: c?."), "a b c")
	want(t, "empty", safeName("???"), "Series")
	if n := safeName(strings.Repeat("ț", 200)); len(n) > 100 {
		t.Fatal("too long")
	}
}

func TestTwoSeasonsLeaveNoFolders(t *testing.T) {
	s, api := setup(t)
	next := ep("n1", 1, "2027-01-14")
	next.Season = 3
	api.events = append(api.events, next)
	run(t, s)
	for _, id := range []string{"e7", "n1"} {
		api.files[id] = []string{"/mnt/media/tv/" + id + ".mkv"}
	}
	want(t, "removed", len(run(t, s).Removed), 2)
	os.Mkdir(filepath.Join(s.Set.Folder, "Dark Harbor {tvdb-42}/Season 02"), 0o755) // left behind
	run(t, s)
	if exists(s, "Dark Harbor {tvdb-42}") {
		t.Fatal("an empty folder stays")
	}
}
