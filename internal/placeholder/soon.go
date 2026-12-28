package placeholder

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/silo"
	"github.com/nomaxro/silo-plugin-upcoming-episodes/internal/tmdb"
)

// Titles is what the sync needs from TMDB.
type Titles interface {
	Title(ctx context.Context, mediaType string, id int, language string) (tmdb.Title, error)
	PosterImage(ctx context.Context, path string) ([]byte, error)
}

// soonDir is the only path of the library of requested titles.
func (s *Syncer) soonDir() string { return filepath.Join(s.Base, "coming-soon") }

func (s *Syncer) soonName() string {
	if s.Set.Language == "en" {
		return "Coming Soon"
	}
	return "În curând"
}

// file is one file a requested title should have.
type file struct {
	id, path, text string // text is what the list compares; the content of all but a poster
	poster         string // set for a poster, which is downloaded only when it changes
}

// syncSoon keeps one entry per movie or series that was requested, approved and
// is in no library yet. Nothing in it carries a TMDB, TVDB or IMDb id: Silo
// counts a request as fulfilled as soon as any library holds its id.
func (s *Syncer) syncSoon(ctx context.Context, own *silo.Library, report *Report) error {
	if !s.Set.Requested {
		return s.removeOwn(ctx, own, s.soonDir(), report)
	}
	if s.Titles == nil {
		report.Notes = append(report.Notes, "requested titles need a TMDB key, so they were left as they are")
		return nil
	}
	if own != nil && !own.Enabled {
		report.Notes = append(report.Notes, own.Name+": the library is turned off, so nothing was changed")
		return nil
	}
	requests, err := s.API.Requests(ctx, "in_progress")
	if err != nil {
		return err
	}
	dir, ledger, done, err := s.open(s.soonDir(), !s.Set.DryRun)
	if err != nil {
		return err
	}
	defer done()

	// ---- Decide, reading only ----
	taken := map[string]string{} // folder -> title key
	for id, entry := range ledger.Entries {
		taken[strings.ToLower(seriesFolder(entry.Path))] = titleKey(id)
	}
	wanted, seen, keep := map[string]bool{}, map[string]bool{}, map[string]bool{} // keep: could not be read
	var writes []change
	var failed []error
	for _, r := range requests {
		key := fmt.Sprintf("%s-%d", r.MediaType, r.TMDB)
		if r.ContentID != "" || r.TMDB <= 0 || seen[key] || (r.MediaType != "movie" && r.MediaType != "series") {
			continue
		}
		seen[key] = true
		title, err := s.Titles.Title(ctx, r.MediaType, r.TMDB, s.Set.Language)
		if err != nil {
			keep[key] = true
			failed = append(failed, fmt.Errorf("%s: %w", r.Title, err))
			continue
		}
		if title.Name == "" {
			title.Name = r.Title
		}
		for _, f := range s.files(r.MediaType, key, title, folderFor(key, title, ledger, taken)) {
			entry, have := ledger.Entries[f.id]
			next := Entry{Path: f.path, Text: f.text}
			if have {
				current, err := dir.state(entry)
				if err != nil {
					return err
				}
				if current == foreign {
					wanted[f.id] = true
					report.Notes = append(report.Notes, entry.Path+": changed by someone else, left alone")
					continue
				}
				next.Path = entry.Path
				if current == ours && entry.Text == next.Text {
					wanted[f.id] = true
					continue
				}
			} else if dir.exists(next.Path) {
				report.Notes = append(report.Notes, next.Path+": already there and not written by this plugin, left alone")
				continue
			}
			data := []byte(f.text)
			if f.poster != "" {
				wanted[f.id] = have
				if s.Set.DryRun {
					continue
				}
				if data, err = s.Titles.PosterImage(ctx, f.poster); err != nil {
					failed = append(failed, fmt.Errorf("%s, poster: %w", r.Title, err))
					continue
				}
			}
			wanted[f.id] = true
			writes = append(writes, change{f.id, next, data, have})
		}
	}
	var removals []string
	for id := range ledger.Entries {
		if !wanted[id] && !keep[titleKey(id)] {
			removals = append(removals, id)
		}
	}
	sort.Strings(removals)

	// ---- Act ----
	err = s.apply(ctx, dir, &ledger, s.soonDir(), own, removals, writes, report, func() error {
		report.Libraries = append(report.Libraries, s.soonName()+" made")
		if s.Set.DryRun {
			return nil
		}
		return s.API.CreateLocalLibrary(ctx, s.soonName(), s.soonDir(), s.Set.Language)
	})
	return errors.Join(append(failed, err)...)
}

func titleKey(id string) string {
	key, _, _ := strings.Cut(id, "/")
	return key
}

// folderFor is a title's folder: the one it has, or a free one. Two titles can
// share a name and a year.
func folderFor(key string, title tmdb.Title, ledger Ledger, taken map[string]string) string {
	if entry, ok := ledger.Entries[key+"/nfo"]; ok {
		return seriesFolder(entry.Path)
	}
	base := safeName(title.Name)
	if len(title.First) >= 4 {
		base += " (" + title.First[:4] + ")"
	}
	name := base
	for n := 2; ; n++ {
		if owner := taken[strings.ToLower(name)]; owner == "" || owner == key {
			taken[strings.ToLower(name)] = key
			return name
		}
		name = fmt.Sprintf("%s - %d", base, n)
	}
}

type nfo struct {
	XMLName   xml.Name
	Title     string `xml:"title"`
	Year      string `xml:"year,omitempty"`
	Premiered string `xml:"premiered,omitempty"`
	Tagline   string `xml:"tagline,omitempty"`
	Plot      string `xml:"plot,omitempty"`
	Season    int    `xml:"season,omitempty"`
	Episode   int    `xml:"episode,omitempty"`
	Aired     string `xml:"aired,omitempty"`
}

func (n nfo) text(root string) string {
	n.XMLName.Local = root
	data, _ := xml.MarshalIndent(n, "", "  ") // a struct of strings and numbers cannot fail
	return xml.Header + string(data) + "\n"
}

// files lists what a title's folder holds. The date is in the video too: Silo
// reads a folder again when its video changes.
func (s *Syncer) files(mediaType, key string, t tmdb.Title, folder string) []file {
	line := s.soonText(mediaType, t)
	about := nfo{Title: t.Name, Tagline: line, Plot: strings.TrimSpace(line + ".\n\n" + t.Overview)}
	if len(t.First) >= 4 {
		about.Year = t.First[:4]
	}
	video := t.Name + "\n" + line + "\n"
	var out []file
	if mediaType == "movie" {
		about.Premiered = t.Digital
		out = []file{
			{id: key + "/nfo", path: folder + "/movie.nfo", text: about.text("movie")},
			{id: key + "/video", path: folder + "/" + folder + ".mp4", text: video},
		}
	} else {
		about.Premiered = t.First
		episode := nfo{Title: line, Season: 1, Episode: 1}
		if t.Next != nil {
			episode = nfo{Title: t.Next.Name, Season: t.Next.Season, Episode: t.Next.Number, Aired: t.Next.Date}
		}
		code := fmt.Sprintf("S%02dE%02d", episode.Season, episode.Episode)
		if episode.Title == "" {
			episode.Title = code
		}
		name := fmt.Sprintf("%s/Season %02d/%s - %s", folder, episode.Season, safeName(t.Name), code)
		out = []file{
			{id: key + "/nfo", path: folder + "/tvshow.nfo", text: about.text("tvshow")},
			{id: key + "/" + code + "-nfo", path: name + ".nfo", text: episode.text("episodedetails")},
			{id: key + "/" + code, path: name + ".mp4", text: video},
		}
	}
	if t.Poster != "" {
		out = append(out, file{id: key + "/poster", path: path.Join(folder, "poster.jpg"), text: t.Poster, poster: t.Poster})
	}
	return out
}

// soonText is the line that says when a requested title comes out.
func (s *Syncer) soonText(mediaType string, t tmdb.Title) string {
	english := s.Set.Language == "en"
	pick := func(ro, en string) string {
		if english {
			return en
		}
		return ro
	}
	if mediaType == "movie" {
		date, err := time.Parse(time.DateOnly, t.Digital)
		switch {
		case err != nil:
			return pick("Data lansării digitale nu este anunțată", "Digital release date not announced")
		case date.Add(12 * time.Hour).Before(s.today()):
			return pick("Disponibil digital din ", "Out digitally since ") + dateText(date, s.Set.Language) + pick(", se așteaptă descărcarea", ", waiting for the download")
		}
		return pick("Lansare digitală: ", "Digital release: ") + dateText(date, s.Set.Language)
	}
	if t.Next != nil {
		if date, err := time.Parse(time.DateOnly, t.Next.Date); err == nil {
			return fmt.Sprintf(pick("Următorul episod, S%02dE%02d: ", "Next episode, S%02dE%02d: "), t.Next.Season, t.Next.Number) + dateText(date, s.Set.Language)
		}
	}
	if t.Started {
		return pick("Cerut, se așteaptă descărcarea", "Requested, waiting for the download")
	}
	return pick("Data lansării nu este anunțată", "Release date not announced")
}
