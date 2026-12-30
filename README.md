# boxdbot

A Discord bot for Letterboxd members, in the spirit of .fmbot. Every command works as `/name` and `b.name`. Set `PREFIX` to use something other than `b.`.

## Setup

1. Create an app at <https://discord.com/developers/applications>. Under **Bot**, copy the token and turn on **Message Content Intent** (the `b.` commands need it, and the bot won't connect without it).
2. Get a free TMDB key at <https://www.themoviedb.org/settings/api>. Without one the bot runs, but has no iceberg, runtimes, genres or posters.
3. Create a free Postgres database at <https://supabase.com>. Under **Connect**, copy the **Session pooler** string (port 5432) and put your database password in it. If the password has symbols, percent-encode them, or reset it to letters and digits.
4. `cp .env.example .env` and fill in `DISCORD_TOKEN`, `TMDB_KEY` and `DATABASE_URL`.
5. Invite the bot, with your app's ID in place of `APP_ID`:
   `https://discord.com/oauth2/authorize?client_id=APP_ID&scope=bot+applications.commands&permissions=117760`
   To let it delete exports posted in public by mistake, also grant Manage Messages.
6. `go run .`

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
| `profile`, `recent`, `review`, `top` | A member's stats, latest logs, latest review and rankings |
| `affinity` | Who in the server shares your taste |
| `taste @user` | Detailed comparison: shared favourites, disagreements, directors, genres |
| `iceberg [month\|6months\|year\|all]` | Films from blockbusters down to deep cuts |
| `receipt [week\|month\|year\|all]` | A receipt of watched films |
| `grid [recent\|top] [2-5]` | Poster collage |
| `film <title>` | Film details and who in the server has seen it |
| `watchlist [@user]` | Random pick from your watchlist, or one you share |
| `leaderboard [films\|hours\|year]` | Server ranking |
| `feed [all\|reviews\|off] #channel [@role]` | Post new logs and reviews (needs Manage Server) |
| `follow @user` | Get pinged when they log something; repeat to stop |
| `announce on\|off` | Keep your own logs out of server feeds |
| `unlink` | Remove your link and data |

## Where the data comes from

Letterboxd blocks bots from profile, film list and diary pages, and its terms prohibit scraping. The bot uses:

- **RSS feeds** (`letterboxd.com/<user>/rss/`) for new logs and reviews. A feed holds only about the last 10 logs.
- **Exports** that members download from Letterboxd and pass to `/import`, for everything older. The bot reads only the username from the export's profile file, not the email address in it.
- **TMDB** for genres, cast, runtime, posters and popularity.

The terms are broad enough that they may cover automated RSS reading too, so ask Letterboxd before running this for a large audience.

Requests to Letterboxd are at least 2 seconds apart, and stop for 30 minutes if it refuses one.

## How affinity works

60% how closely two people rate the same films, 25% how much of their viewing overlaps, 15% how alike their genre mixes are. Rating agreement counts for less when few films are rated by both. See `internal/stats/stats.go`.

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
