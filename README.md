# Coming Soon: a plugin for Silo

**English** | [Română](README.ro.md)

Shows episodes that have not aired yet in Silo. For each upcoming episode in Silo's calendar, the plugin keeps a small file that cannot be played, in a library of its own named "Upcoming Episodes" (or „Episoade viitoare”). Silo lists the episode, with its release date, in the series you already have, in every app.

With a free TMDB key, it also shows the movies and new series that were **requested and approved but have not arrived yet**, in a second library, "Coming Soon" (or „În curând”), with a movie's digital release date or a series' next episode date.

Up to version 0.5.0 the plugin was named "Upcoming Episodes". Its ID, folder, log lines and this repository keep that name, so an update keeps your settings.

This is an independent plugin, not published by the Silo project.

## Screenshots

Made on a test server with made-up titles and artwork.

Requested and approved titles that have not arrived are in the "Coming Soon" library:

![Coming Soon library with two movies and a series](docs/screenshots/coming-soon.png)

Each shows its release date:

![Page of a requested movie with its digital release date](docs/screenshots/requested-movie.png)

For series you already have: without the plugin, a dated season that has no file yet is not listed:

![Series page without the plugin: only season 1](docs/screenshots/before.png)

With the plugin, the season and its release dates appear:

![Series page with the plugin: season 2 with four upcoming episodes and their dates](docs/screenshots/after.png)

The plugin's settings:

![Plugin settings page](docs/screenshots/settings.png)

## Install

1. **Create an API key** in Silo, on an administrator account, without scopes. The key has full access to the server: do not use it anywhere else, and revoke it if you uninstall the plugin.
2. **Upload the plugin** on Silo's plugin administration page: `plugin-linux-amd64`, or `plugin-linux-arm64` for ARM servers.
3. **Paste the key** into the plugin's settings, choose the language (Romanian by default) and save.

The plugin does the rest within the hour, or at once when you run "Sync Coming Soon" from the task list:

- it creates its folder next to Silo's plugins (in the standard container: `/config/silo/upcoming-episodes`);
- it creates the placeholders for every enabled series library;
- it creates its library, with the language and metadata sources of your first series library.

## Requested titles

1. Create a free account on [themoviedb.org](https://www.themoviedb.org) and copy the API key from the API page of your account settings.
2. Paste it into "TMDB key" in the plugin's settings and save.

- Only requests that an administrator approved, or Silo approved automatically, are shown. Pending, declined, cancelled and failed ones are not.
- A movie shows its earliest digital release in any country, never the theatrical date. If there is none yet, it says "Digital release date not announced".
- A series shows its next episode. A new season of a series you already have stays with that series, as an upcoming episode.
- A title goes away when it arrives in a library, or when its request is closed.
- Everyone with access to the library sees what was requested, but not by whom.
- These entries carry no TMDB, TVDB or IMDb ID, on purpose: Silo takes a request as fulfilled once any library holds its ID. Do not use "Identify" on them and do not add online metadata sources to this library.
- Turning "Requested titles" off deletes the library and its placeholders. The requests stay as they are.
- The plugin sends TMDB only your key, the TMDB number of each title and the language.

This plugin uses the TMDB API but is not endorsed or certified by TMDB.

## Updating and testing

When updating from 0.2, it moves the placeholders out of your libraries by itself.

Nothing has to change in Docker, Proxmox or LXC. The address `http://127.0.0.1:8080` is already filled in; change it only if Silo listens on another port inside the container.

To see first what it would do, turn on "Dry run", run the task and read the server's log:

```bash
docker logs --since 1h silo-server 2>&1 | grep upcoming-episodes
```

## Uninstall

Turn on "Remove everything" and run the task once. The plugin deletes the placeholders and its libraries. Wait a minute, check that the upcoming episodes are gone, then uninstall it.

## Rules

- It runs every hour. The first run can take a few minutes: work continues in the background even if Silo shows the task as finished, and the log says when it is done.
- It creates placeholders for episodes from today up to 30 days ahead ("Days ahead", at most 180). Raise it for seasons announced earlier.
- It deletes a placeholder when the real file appears, when the episode leaves the calendar, or 7 days after release (configurable). It rewrites the placeholder if the date changes.
- If someone requested a season, its placeholders go away the day before each episode airs: Silo would otherwise count them as arrived and close the request.
- It writes only in its own folder and deletes only files it created that have not changed since; it lists them in `.silo-upcoming-episodes.json`.
- It does not modify your libraries. Exception: it takes out the folder that version 0.2 added to them.
- If you turn one of its libraries off, the plugin stops changing it.
- If Silo does not answer, it stops without deleting anything. A completely empty calendar deletes nothing except expired placeholders.

## Why a separate library and a file that cannot be played

- Silo keeps the date an episode was added, and its new episode notice, per library. In a separate library, a placeholder does not use up those of the real episode.
- A placeholder is a text file under a video's name. Silo lists the episode, marks the file unreadable and refuses to play it, so playback cannot mark it watched.

## Known limits

- Silo's web client writes "Damaged file" under an upcoming episode. The label comes from Silo and goes away when the real episode arrives.
- If you are up to date with a series, its placeholder shows up in "Next Up". Do not dismiss the card: Silo would drop the whole series from the row.
- If you are up to date with a series, the new episode notification can come when the placeholder is created, not when the real episode arrives.
- Placeholders show up in "Recently Added" on the home screen.
- An account limited to certain libraries does not see placeholders until it gets access to the plugin's library. An account without limits sees them all.
- The plugin's library is listed in the apps next to the others.
- Series without a TVDB, TMDB or IMDb ID are skipped.
- A season with a placeholder kept after its release can look complete to Silo, so requesting that season can be refused until the placeholder is gone. Set "Days to keep after release" to 0 to shorten this.
- Specials (season 0) are not in Silo's calendar.
- Series with an episode order other than the default have not been tested.
- The ARM64 build has been compiled but not run.

## Development

```bash
make test
```

```bash
make build
```

To publish a release, raise the version in `manifest.json`, push to `main`, then run the "Release" workflow from the Actions tab.

## License

Copyright (C) 2026 nomaxro. Licensed under the GNU Affero General Public License, version 3 only (`AGPL-3.0-only`). See [LICENSE](LICENSE).
