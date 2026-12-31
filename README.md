# boxdbot

A Discord bot for Letterboxd members, in the spirit of .fmbot. Every command works as `/name` and `b.name`. Set `PREFIX` to use something other than `b.`.

## Setup

1. Create an app at <https://discord.com/developers/applications>. Under **Bot**, copy the token and turn on **Message Content Intent** (the `b.` commands need it, and the bot won't connect without it).
2. Get a free TMDB key at <https://www.themoviedb.org/settings/api>. Without one the bot runs, but has no iceberg, runtimes, genres or pictures.
3. Create a free Postgres database at <https://supabase.com>. Under **Connect**, copy the **Session pooler** string (port 5432) and put your database password in it. If the password has symbols, percent-encode them, or reset it to letters and digits.
4. `cp .env.example .env` and fill in `DISCORD_TOKEN`, `TMDB_KEY` and `DATABASE_URL`.

5. `go run .`

With Docker: `docker build -t boxdbot . && docker run -d --env-file .env boxdbot`

### Hosting on Render for free

1. In `render.yaml`, set `region` to the one nearest your Supabase project.
2. Push this repo to GitHub, choose **New > Blueprint** in Render, pick the repo, and enter the three secrets when asked.
3. Render puts a free service to sleep after 15 minutes without a request. In UptimeRobot, cron-job.org or similar, request `https://<your-service>.onrender.com/healthz` every 5 minutes.

Things to know:

- Free services share 750 hours a month per workspace, and this one uses up to 744. Don't run another alongside it.
- Render may restart a free service at any time. The bot is then away for about a minute; its data is in Supabase.
- During a deploy the old and new copies overlap briefly, so a command may be answered twice.
- If the logs say `Letterboxd refused a request`, Letterboxd is blocking Render's servers and the bot needs another host.

## Commands

| Command | What it does |
| --- | --- |
| `link <username>` | Link a Letterboxd account |
| `import` | Add full history from a Letterboxd export ZIP |
| `refresh [me\|server] [@user]` | Check Letterboxd for new logs now, for one member or everyone in the server (change with POLL_MINUTES env variable) |
| `profile`, `recent`, `review`, `top` | A member's stats, latest logs, latest review and rankings |
| `affinity [@user]` | Server neighbours: who here has the closest taste, with a score for films, directors, genres and countries |
| `taste @user [month\|6months\|year\|all]` | Side-by-side comparison, with tabs for films, directors, actors, genres and countries |
| `iceberg [month\|6months\|year\|all]` | Films from blockbusters down to deep cuts |
| `receipt [week\|month\|year\|all]` | A receipt of watched films |
| `grid [recent\|top] [2-5]` | Widescreen film strip of stills |
| `film <title>` | Film details and who in the server has seen it |
| `director <name>` | Who in the server has seen a director's films, and which ones |
| `jumble` | Guess a film from your library by its scrambled title; anyone in the channel can answer |
| `watchlist [@user]` | Random pick from your watchlist, or one you share |
| `leaderboard [films\|hours\|year]` | Server ranking |
| `feed [all\|reviews\|off] #channel [@role]` | Post new logs and reviews (needs Manage Server) |
| `follow @user` | Get pinged when they log something; repeat to stop |
| `announce on\|off` | Keep your own logs out of server feeds |
| `unlink` | Remove your link and data |

## Dashboard

A page for the bot's owner at `/dashboard` lists the servers the bot is in, with their size and number of linked members. For each server you can:

- **Turn off**: the bot stays in the server but ignores commands and posts nothing to its feed. Films logged meanwhile are not posted later. This lasts through restarts, and through being removed and invited again, until you turn it on.
- **Leave server**: the bot leaves, and its settings for that server are deleted. Anyone who can add bots there may invite it back.

It needs `DASHBOARD_PASSWORD`, at least 12 characters; without one there is no dashboard. On Render, `render.yaml` generates the password: find it under **Environment**, then open `https://<your-service>.onrender.com/dashboard`. Elsewhere also set `PORT` (with Docker, publish it with `-p`), and put HTTPS in front if the page can be reached from outside.

Changing the password logs everyone out. Ten wrong passwords block logging in for up to ten minutes.

## Web pages

The front page at `/` has a button that adds the bot to a server, with a collage of film posters behind it, and lists the commands. Its text is in `internal/bot/home.html` and the collage is `internal/bot/collage.webp`. For others to use the button, turn on **Public Bot** under **Bot** in the Discord Developer Portal.

The bot serves its terms of service at `/terms` and its privacy policy at `/privacy`, on Render `https://<your-service>.onrender.com/terms` and `/privacy`. Put both links in the Discord Developer Portal under **General Information**. To change the text, edit `terms.md` and `privacy.md` in `internal/legal` and deploy. Elsewhere than on Render, set `PORT` as for the dashboard.

## Profile

The bot's status shows a film it is "watching", a new one every three hours, and its profile banner changes to a still from that film, or its poster if there is no still. This replaces any banner set in the Discord Developer Portal, and needs `TMDB_KEY`; without one the banner is left alone. The films are listed in `internal/bot/presence.go`.

## Where the data comes from

Letterboxd blocks bots from profile, film list and diary pages, and its terms prohibit scraping. The bot uses:

- **RSS feeds** (`letterboxd.com/<user>/rss/`) for new logs and reviews. A feed holds only about the last 10 logs.
- **Exports** that members download from Letterboxd and pass to `/import`, for everything older. The bot reads only the username from the export's profile file, not the email address in it.
- **TMDB** for genres, countries, cast, runtime, stills, posters and popularity.

The terms are broad enough that they may cover automated RSS reading too, so ask Letterboxd before running this for a large audience.

Requests to Letterboxd are at least 2 seconds apart, and stop for 30 minutes if it refuses one.

## How the iceberg works

A film's tier depends on how many people rated it on TMDB: 15,000 or more for the tip, then 6,000, 2,000, 600 and 120, and fewer at the bottom. Within a tier the member's best rated films come first. The limits are `TierFloors` in `internal/stats/stats.go`.

Counts are fetched again every week for films from this year and last, and every 90 days for others. Exports have no TMDB IDs, so those films are found by title and year. If a film of the same title from a year earlier or later is far better known, the bot takes that one.

## How affinity works

It follows [.fmbot](https://github.com/fmbot-discord/fmbot)'s affinity, adapted from music to films:

1. Each member's films are ranked by rating and like, and their directors, genres and countries by number of films.
2. Everything two members share scores points by the lower of its two ranks, so what both put near the top counts most. A film scores less the further apart its ratings are.
3. The points become a percentage of the most the two could have scored. Films from the last 90 days count double on top, if both members have some.
4. The total is 60% films, 30% directors, 5% genres and 5% countries. Nearly everyone shares genres and countries, so those only nudge it.

Film and director scores are doubled, because even close friends share a minority of them, and count for less when only a few are shared. The score is the same whichever of the two asks. See `Overlaps` in `internal/store/store.go` and `Score` in `internal/stats/stats.go`.

## Development

Tests need no tokens. Those that use the database are skipped unless you give them one:

```sh
docker run -d --rm --name boxdbot-pg -e POSTGRES_PASSWORD=pw -p 127.0.0.1:55432:5432 postgres:17-alpine
TEST_DATABASE_URL=postgres://postgres:pw@127.0.0.1:55432/postgres go test ./...
```

Set `DEV_GUILD_ID` to register slash commands in one server only.
`RENDER_DIR=/some/dir go test ./internal/render` keeps the sample images.

## Credits

- Iceberg photo: [Uwe Kils (iceberg) and Wiska Bodo (sky)](https://commons.wikimedia.org/wiki/File:Iceberg.jpg), [CC BY-SA 3.0](https://creativecommons.org/licenses/by-sa/3.0/), cropped. Iceberg pictures the bot makes are under the same licence.
- Fira Sans font: SIL Open Font License, see `internal/render/fonts/OFL.txt`.
