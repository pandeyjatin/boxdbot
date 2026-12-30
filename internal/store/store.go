// Package store keeps members, films and their logs in Postgres.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"boxdbot/internal/letterboxd"
	"boxdbot/internal/tmdb"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

var ErrNotLinked = errors.New("no linked account")

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	username     TEXT PRIMARY KEY,
	display_name TEXT NOT NULL DEFAULT '',
	linked_at    BIGINT NOT NULL,
	polled_at    BIGINT NOT NULL DEFAULT 0,
	imported_at  BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS users (
	discord_id TEXT PRIMARY KEY,
	username   TEXT NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
	announce   BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX IF NOT EXISTS users_username ON users(username);
CREATE TABLE IF NOT EXISTS guild_users (
	guild_id   TEXT NOT NULL,
	discord_id TEXT NOT NULL,
	PRIMARY KEY (guild_id, discord_id)
);
CREATE TABLE IF NOT EXISTS films (
	id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	key       TEXT NOT NULL UNIQUE,
	title     TEXT NOT NULL,
	year      INTEGER NOT NULL,
	tmdb_id   INTEGER NOT NULL DEFAULT 0,
	tmdb_type TEXT NOT NULL DEFAULT '',
	poster    TEXT NOT NULL DEFAULT '',
	genres    TEXT NOT NULL DEFAULT '',
	directors TEXT NOT NULL DEFAULT '',
	actors    TEXT NOT NULL DEFAULT '',
	overview  TEXT NOT NULL DEFAULT '',
	runtime   INTEGER NOT NULL DEFAULT 0,
	votes     INTEGER NOT NULL DEFAULT 0,
	state     INTEGER NOT NULL DEFAULT 0 -- 0 to do, 1 has metadata, 2 not on TMDB
);
CREATE INDEX IF NOT EXISTS films_state ON films(state);
-- Added later. NULL marks films whose metadata predates these columns; the
-- metadata worker fetches those again, and they stay usable until it does.
ALTER TABLE films ADD COLUMN IF NOT EXISTS countries TEXT;
ALTER TABLE films ADD COLUMN IF NOT EXISTS backdrop TEXT;
-- Whether tmdb_id came from Letterboxd, not from a search that may be wrong, and
-- when the metadata was last fetched.
ALTER TABLE films ADD COLUMN IF NOT EXISTS tmdb_sure BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE films ADD COLUMN IF NOT EXISTS fetched_at BIGINT NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS library (
	username TEXT NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
	film_id  BIGINT NOT NULL REFERENCES films(id),
	rating   DOUBLE PRECISION NOT NULL DEFAULT 0,
	liked    BOOLEAN NOT NULL DEFAULT FALSE,
	added    TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (username, film_id)
);
CREATE INDEX IF NOT EXISTS library_film ON library(film_id);
CREATE TABLE IF NOT EXISTS entries (
	id        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	username  TEXT NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
	film_id   BIGINT NOT NULL REFERENCES films(id),
	watched   TEXT NOT NULL,
	logged_at BIGINT NOT NULL,
	rating    DOUBLE PRECISION NOT NULL DEFAULT 0,
	rewatch   BOOLEAN NOT NULL DEFAULT FALSE,
	liked     BOOLEAN NOT NULL DEFAULT FALSE,
	review    TEXT NOT NULL DEFAULT '',
	spoilers  BOOLEAN NOT NULL DEFAULT FALSE,
	link      TEXT NOT NULL DEFAULT '',
	UNIQUE (username, film_id, watched)
);
CREATE TABLE IF NOT EXISTS watchlist (
	username TEXT NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
	film_id  BIGINT NOT NULL REFERENCES films(id),
	PRIMARY KEY (username, film_id)
);
CREATE TABLE IF NOT EXISTS seen (
	username TEXT NOT NULL REFERENCES accounts(username) ON DELETE CASCADE,
	entry_id TEXT NOT NULL,
	reviewed BOOLEAN NOT NULL,
	PRIMARY KEY (username, entry_id)
);
CREATE TABLE IF NOT EXISTS guilds (
	guild_id     TEXT PRIMARY KEY,
	feed_channel TEXT NOT NULL DEFAULT '',
	feed_mode    TEXT NOT NULL DEFAULT 'off',
	feed_role    TEXT NOT NULL DEFAULT ''
);
-- Servers the owner turned the bot off in. Apart from guilds, because this has to
-- outlast the bot being removed and invited again.
CREATE TABLE IF NOT EXISTS guilds_off (
	guild_id TEXT PRIMARY KEY,
	name     TEXT NOT NULL
);
-- How often each command was used. guild_id is empty for direct messages.
CREATE TABLE IF NOT EXISTS usage (
	day      DATE NOT NULL,
	guild_id TEXT NOT NULL,
	command  TEXT NOT NULL,
	uses     BIGINT NOT NULL,
	PRIMARY KEY (day, guild_id, command)
);
CREATE TABLE IF NOT EXISTS follows (
	guild_id    TEXT NOT NULL,
	follower_id TEXT NOT NULL,
	target_id   TEXT NOT NULL,
	PRIMARY KEY (guild_id, follower_id, target_id)
);`

type Store struct {
	db       *sql.DB
	received atomic.Int64
}

// Received is how many bytes the database has sent since the start. Free database
// plans meter that.
func (s *Store) Received() int64 { return s.received.Load() }

type countingConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// Tables live in their own schema because hosts such as Supabase can serve the
// default one through a public API.
const defaultSchema = "boxdbot"

func Open(ctx context.Context, url string) (*Store, error) {
	return OpenSchema(ctx, url, defaultSchema)
}

// OpenSchema is Open with another schema name, so tests can share a server.
func OpenSchema(ctx context.Context, url, name string) (*Store, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL: %w", err) // pgx leaves the password out
	}
	if cfg.Port == 6543 {
		return nil, errors.New("DATABASE_URL uses Supabase's transaction pooler; use the Session pooler string (port 5432)")
	}
	s := &Store{}
	dial := cfg.DialFunc
	cfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return countingConn{c, &s.received}, nil
	}
	quoted := pgx.Identifier{name}.Sanitize()
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET search_path TO `+quoted)
		return err
	}))
	db.SetMaxOpenConns(4)                   // free plans allow few connections
	db.SetConnMaxIdleTime(10 * time.Minute) // longer than between checks for due feeds, which keep one ready
	db.SetConnMaxLifetime(30 * time.Minute)
	s.db = db
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil { // two copies may start at once during a deploy
			return err
		}
		if _, err := tx.ExecContext(ctx, `CREATE SCHEMA IF NOT EXISTS `+quoted); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, schema)
		return err
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("preparing database: %w", err)
	}
	return s, nil
}

// lock serialises the few operations that need it, until the transaction ends.
func lock(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7203118)`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func collect[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func scanString(r *sql.Rows) (s string, err error) { return s, r.Scan(&s) }

// ---- members ----

type User struct {
	DiscordID   string
	Username    string
	DisplayName string
	Announce    bool
	Imported    bool
}

const userCols = `u.discord_id, u.username, a.display_name, u.announce, a.imported_at > 0
	FROM users u JOIN accounts a USING (username)`

func (s *Store) User(ctx context.Context, discordID string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT `+userCols+` WHERE u.discord_id = $1`, discordID).
		Scan(&u.DiscordID, &u.Username, &u.DisplayName, &u.Announce, &u.Imported)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotLinked
	}
	return u, err
}

func (s *Store) users(ctx context.Context, where string, args ...any) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` `+where, args...)
	return collect(rows, err, func(r *sql.Rows) (u User, err error) {
		return u, r.Scan(&u.DiscordID, &u.Username, &u.DisplayName, &u.Announce, &u.Imported)
	})
}

// GuildUsers lists the linked members the bot has met in a server.
func (s *Store) GuildUsers(ctx context.Context, guildID string) ([]User, error) {
	return s.users(ctx, `JOIN guild_users g USING (discord_id) WHERE g.guild_id = $1 ORDER BY u.username`, guildID)
}

func (s *Store) UsersOf(ctx context.Context, username string) ([]User, error) {
	return s.users(ctx, `WHERE u.username = $1`, username)
}

// Link points a Discord user at a Letterboxd account, replacing any earlier link.
func (s *Store) Link(ctx context.Context, discordID, username, displayName string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		// Without this, someone else unlinking the same account right now could
		// count it as unused and delete it.
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO accounts (username, display_name, linked_at) VALUES ($1, $2, $3)
			ON CONFLICT (username) DO UPDATE SET display_name = excluded.display_name`,
			username, displayName, time.Now().Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO users (discord_id, username) VALUES ($1, $2)
			ON CONFLICT (discord_id) DO UPDATE SET username = excluded.username`, discordID, username); err != nil {
			return err
		}
		return dropOrphans(ctx, tx)
	})
}

// Unlink forgets a member, and the account's data if nobody else is linked to it.
func (s *Store) Unlink(ctx context.Context, discordID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM users WHERE discord_id = $1`,
			`DELETE FROM guild_users WHERE discord_id = $1`,
			`DELETE FROM follows WHERE follower_id = $1 OR target_id = $1`,
		} {
			if _, err := tx.ExecContext(ctx, q, discordID); err != nil {
				return err
			}
		}
		return dropOrphans(ctx, tx)
	})
}

func dropOrphans(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE username NOT IN (SELECT username FROM users)`)
	return err
}

func (s *Store) SetAnnounce(ctx context.Context, discordID string, on bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET announce = $1 WHERE discord_id = $2`, on, discordID)
	return err
}

// Meet records that a linked member is in a server. Unlinked users are not recorded.
func (s *Store) Meet(ctx context.Context, guildID, discordID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO guild_users (guild_id, discord_id)
		SELECT $1, discord_id FROM users WHERE discord_id = $2 ON CONFLICT DO NOTHING`, guildID, discordID)
	return err
}

// Leave forgets that a member is in a server.
func (s *Store) Leave(ctx context.Context, guildID, discordID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM guild_users WHERE guild_id = $1 AND discord_id = $2`, guildID, discordID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM follows WHERE guild_id = $1 AND (follower_id = $2 OR target_id = $2)`, guildID, discordID)
		return err
	})
}

// ForgetGuild removes a server's settings and memberships, but not that it is
// turned off or how often commands were used there.
func (s *Store) ForgetGuild(ctx context.Context, guildID string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, t := range []string{"guild_users", "follows", "guilds"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+t+` WHERE guild_id = $1`, guildID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) GuildsOf(ctx context.Context, discordID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT guild_id FROM guild_users WHERE discord_id = $1`, discordID)
	return collect(rows, err, scanString)
}

// ---- films and logs ----

type Film struct {
	ID        int64
	Title     string
	Year      int
	TMDBID    int
	TMDBType  string
	Poster    string
	Backdrop  string
	Genres    []string
	Countries []string
	Directors []string
	Actors    []string
	Overview  string
	Runtime   int
	Votes     int
	HasMeta   bool
}

func (f Film) Name() string {
	if f.Year == 0 {
		return f.Title
	}
	return fmt.Sprintf("%s (%d)", f.Title, f.Year)
}

const filmCols = `f.id, f.title, f.year, f.tmdb_id, f.tmdb_type, f.poster, f.genres, f.directors, f.actors, f.overview, f.runtime, f.votes, f.state = 1,
	COALESCE(f.countries, ''), COALESCE(f.backdrop, '')`

type filmScan struct {
	f                                    Film
	genres, directors, actors, countries string
}

func (x *filmScan) dest() []any {
	f := &x.f
	return []any{&f.ID, &f.Title, &f.Year, &f.TMDBID, &f.TMDBType, &f.Poster, &x.genres, &x.directors, &x.actors, &f.Overview, &f.Runtime, &f.Votes, &f.HasMeta, &x.countries, &f.Backdrop}
}

func (x *filmScan) film() Film {
	x.f.Genres, x.f.Directors, x.f.Actors, x.f.Countries = split(x.genres), split(x.directors), split(x.actors), split(x.countries)
	return x.f
}

const listSep = "\x1f"

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, listSep)
}

func scanFilm(r *sql.Rows) (Film, error) {
	var x filmScan
	if err := r.Scan(x.dest()...); err != nil {
		return Film{}, err
	}
	return x.film(), nil
}

// Title and year identify a film because that is all an export provides.
func filmKey(title string, year int) string {
	return fmt.Sprintf("%s|%d", strings.ToLower(strings.TrimSpace(title)), year)
}

// The put functions send all rows as one JSON value, so that saving takes a
// handful of round trips however many films there are. Postgres will not update
// the same row twice in one statement, so rows must be unique by key.

type filmRow struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Year     int    `json:"year"`
	TMDBID   int    `json:"tmdb_id"`
	TMDBType string `json:"tmdb_type"`
}

func putRows(ctx context.Context, tx *sql.Tx, query string, rows any, args ...any) error {
	j, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, query, append([]any{string(j)}, args...)...)
	return err
}

// putFilms stores films and returns their IDs by key.
func putFilms(ctx context.Context, tx *sql.Tx, films map[string]filmRow) (map[string]int64, error) {
	list := make([]filmRow, 0, len(films))
	for _, f := range films {
		list = append(list, f)
	}
	// Lock rows in one order everywhere, so two saves cannot deadlock.
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	j, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `INSERT INTO films (key, title, year, tmdb_id, tmdb_type, tmdb_sure)
		SELECT key, title, year, tmdb_id, tmdb_type, tmdb_id > 0
		FROM jsonb_to_recordset($1::jsonb) AS x(key TEXT, title TEXT, year INTEGER, tmdb_id INTEGER, tmdb_type TEXT)
		ON CONFLICT (key) DO UPDATE SET
			-- The feed's TMDB ID is authoritative, so redo metadata that came from a search.
			state     = CASE WHEN excluded.tmdb_id > 0 AND (excluded.tmdb_id, excluded.tmdb_type) <> (films.tmdb_id, films.tmdb_type) THEN 0 ELSE films.state END,
			tmdb_type = CASE WHEN excluded.tmdb_id > 0 THEN excluded.tmdb_type ELSE films.tmdb_type END,
			tmdb_id   = CASE WHEN excluded.tmdb_id > 0 THEN excluded.tmdb_id ELSE films.tmdb_id END,
			tmdb_sure = films.tmdb_sure OR excluded.tmdb_sure
		RETURNING key, id`, string(j))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]int64, len(list))
	for rows.Next() {
		var k string
		var id int64
		if err := rows.Scan(&k, &id); err != nil {
			return nil, err
		}
		ids[k] = id
	}
	return ids, rows.Err()
}

type entryRow struct {
	FilmID   int64   `json:"film_id"`
	Watched  string  `json:"watched"`
	LoggedAt int64   `json:"logged_at"`
	Rating   float64 `json:"rating"`
	Rewatch  bool    `json:"rewatch"`
	Liked    bool    `json:"liked"`
	Review   string  `json:"review"`
	Spoilers bool    `json:"spoilers"`
	Link     string  `json:"link"`
}

func putEntries(ctx context.Context, tx *sql.Tx, username string, ids map[string]int64, es []letterboxd.Entry) error {
	type key struct {
		film    int64
		watched string
	}
	index := map[key]int{}
	list := []entryRow{}
	for _, e := range es {
		row := entryRow{ids[filmKey(e.Title, e.Year)], e.Watched, e.Logged.Unix(), e.Rating, e.Rewatch, e.Liked, e.Review, e.Spoilers, e.Link}
		k := key{row.FilmID, row.Watched}
		i, ok := index[k]
		if !ok {
			index[k] = len(list)
			list = append(list, row)
			continue
		}
		// Logged twice in a day: the later one wins, but keep a review.
		if row.Review == "" {
			row.Review, row.Spoilers, row.Link = list[i].Review, list[i].Spoilers, list[i].Link
		}
		list[i] = row
	}
	return putRows(ctx, tx, `INSERT INTO entries (username, film_id, watched, logged_at, rating, rewatch, liked, review, spoilers, link)
		SELECT $2, film_id, watched, logged_at, rating, rewatch, liked, review, spoilers, link
		FROM jsonb_to_recordset($1::jsonb) AS x(film_id BIGINT, watched TEXT, logged_at BIGINT, rating DOUBLE PRECISION,
			rewatch BOOLEAN, liked BOOLEAN, review TEXT, spoilers BOOLEAN, link TEXT)
		ON CONFLICT (username, film_id, watched) DO UPDATE SET
			rating = excluded.rating, rewatch = excluded.rewatch,
			liked = entries.liked OR excluded.liked,
			logged_at = GREATEST(entries.logged_at, excluded.logged_at),
			spoilers = CASE WHEN excluded.review <> '' THEN entries.spoilers OR excluded.spoilers ELSE entries.spoilers END,
			review = CASE WHEN excluded.review <> '' THEN excluded.review ELSE entries.review END,
			link = CASE WHEN excluded.link <> '' THEN excluded.link ELSE entries.link END`, list, username)
}

type libraryRow struct {
	FilmID int64   `json:"film_id"`
	Rating float64 `json:"rating"`
	Liked  bool    `json:"liked"`
	Added  string  `json:"added"`
}

// putLibrary adds films. A feed knows the current like, an export only adds likes.
func putLibrary(ctx context.Context, tx *sql.Tx, username string, lib map[int64]libraryRow, likesCurrent bool) error {
	list := make([]libraryRow, 0, len(lib))
	for _, r := range lib {
		list = append(list, r)
	}
	return putRows(ctx, tx, `INSERT INTO library (username, film_id, rating, liked, added)
		SELECT $2, film_id, rating, liked, added
		FROM jsonb_to_recordset($1::jsonb) AS x(film_id BIGINT, rating DOUBLE PRECISION, liked BOOLEAN, added TEXT)
		ON CONFLICT (username, film_id) DO UPDATE SET
			rating = CASE WHEN excluded.rating > 0 THEN excluded.rating ELSE library.rating END,
			liked = excluded.liked OR (library.liked AND NOT $3)`, list, username, likesCurrent)
}

// lockAccount makes saves for one account take turns, so that nothing is
// announced twice. It fails if the account was unlinked in the meantime.
func lockAccount(ctx context.Context, tx *sql.Tx, username string) (linked, polled int64, err error) {
	err = tx.QueryRowContext(ctx, `SELECT linked_at, polled_at FROM accounts WHERE username = $1 FOR UPDATE`, username).Scan(&linked, &polled)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotLinked
	}
	return linked, polled, err
}

type News struct {
	letterboxd.Entry
	FilmID int64
}

type seenRow struct {
	EntryID  string `json:"entry_id"`
	Reviewed bool   `json:"reviewed"`
}

// SaveFeed stores a feed and returns the entries worth announcing, oldest first.
//
// The first call for an account only sets the baseline. After that an entry is
// news when it was logged after linking, or when a review was added to an entry
// already seen. Older entries can surface later (deleting a log pulls one back
// into the feed's window) and stay quiet.
func (s *Store) SaveFeed(ctx context.Context, username string, feed *letterboxd.Feed) ([]News, error) {
	var news []News
	err := s.tx(ctx, func(tx *sql.Tx) error {
		linked, polled, err := lockAccount(ctx, tx, username)
		if err != nil {
			return err
		}
		films := map[string]filmRow{}
		entryIDs := []string{}
		for _, e := range feed.Entries {
			k := filmKey(e.Title, e.Year)
			films[k] = filmRow{k, e.Title, e.Year, e.TMDBID, e.TMDBType}
			entryIDs = append(entryIDs, e.ID)
		}
		ids, err := putFilms(ctx, tx, films)
		if err != nil {
			return err
		}
		if err := putEntries(ctx, tx, username, ids, feed.Entries); err != nil {
			return err
		}
		lib := map[int64]libraryRow{}
		filmIDs := []int64{}
		for _, e := range feed.Entries { // oldest first, so the latest rating wins
			id := ids[filmKey(e.Title, e.Year)]
			row := libraryRow{id, e.Rating, e.Liked, e.Watched}
			if row.Rating == 0 {
				row.Rating = lib[id].Rating
			}
			lib[id] = row
			filmIDs = append(filmIDs, id)
		}
		if err := putLibrary(ctx, tx, username, lib, true); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM watchlist WHERE username = $1 AND film_id = ANY($2)`, username, filmIDs); err != nil {
			return err
		}

		rows, err := tx.QueryContext(ctx, `SELECT entry_id, reviewed FROM seen WHERE username = $1 AND entry_id = ANY($2)`, username, entryIDs)
		known, err := collect(rows, err, func(r *sql.Rows) (x seenRow, err error) { return x, r.Scan(&x.EntryID, &x.Reviewed) })
		if err != nil {
			return err
		}
		seen := map[string]bool{} // entry ID to whether it had a review
		for _, x := range known {
			seen[x.EntryID] = x.Reviewed
		}
		fresh := []seenRow{}
		for _, e := range feed.Entries {
			reviewed, before := seen[e.ID]
			if before && (reviewed || !e.IsReview()) {
				continue
			}
			seen[e.ID] = e.IsReview()
			fresh = append(fresh, seenRow{e.ID, e.IsReview()})
			if polled > 0 && (before || e.Logged.Unix() >= linked) {
				news = append(news, News{e, ids[filmKey(e.Title, e.Year)]})
			}
		}
		if err := putRows(ctx, tx, `INSERT INTO seen (username, entry_id, reviewed)
			SELECT $2, entry_id, bool_or(reviewed) FROM jsonb_to_recordset($1::jsonb) AS x(entry_id TEXT, reviewed BOOLEAN) GROUP BY entry_id
			ON CONFLICT (username, entry_id) DO UPDATE SET reviewed = excluded.reviewed`, fresh, username); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET polled_at = $1, display_name = $2 WHERE username = $3`,
			time.Now().Unix(), feed.DisplayName, username)
		return err
	})
	if err != nil {
		return nil, err
	}
	return news, nil
}

// SaveExport merges an export into an account. The watchlist is replaced.
func (s *Store) SaveExport(ctx context.Context, username string, ex *letterboxd.Export) error {
	films := map[string]filmRow{}
	add := func(f letterboxd.Film) {
		k := filmKey(f.Title, f.Year)
		films[k] = filmRow{Key: k, Title: f.Title, Year: f.Year}
	}
	for _, list := range [][]letterboxd.Rated{ex.Watched, ex.Ratings} {
		for _, r := range list {
			add(r.Film)
		}
	}
	for _, list := range [][]letterboxd.Film{ex.Likes, ex.Watchlist} {
		for _, f := range list {
			add(f)
		}
	}
	for _, e := range ex.Entries {
		add(letterboxd.Film{Title: e.Title, Year: e.Year})
	}

	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, _, err := lockAccount(ctx, tx, username); err != nil {
			return err
		}
		ids, err := putFilms(ctx, tx, films)
		if err != nil {
			return err
		}
		lib := map[int64]libraryRow{}
		put := func(f letterboxd.Film, added string, change func(*libraryRow)) {
			id := ids[filmKey(f.Title, f.Year)]
			row, ok := lib[id]
			if !ok {
				row = libraryRow{FilmID: id, Added: added}
			}
			if change != nil {
				change(&row)
			}
			lib[id] = row
		}
		for _, w := range ex.Watched {
			put(w.Film, w.Date, nil)
		}
		for _, r := range ex.Ratings {
			put(r.Film, r.Date, func(l *libraryRow) { l.Rating = r.Rating })
		}
		for _, f := range ex.Likes {
			put(f, "", func(l *libraryRow) { l.Liked = true })
		}
		for _, e := range ex.Entries {
			put(letterboxd.Film{Title: e.Title, Year: e.Year}, e.Watched, nil)
		}
		if err := putLibrary(ctx, tx, username, lib, false); err != nil {
			return err
		}
		if err := putEntries(ctx, tx, username, ids, ex.Entries); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM watchlist WHERE username = $1`, username); err != nil {
			return err
		}
		want := []int64{}
		for _, f := range ex.Watchlist {
			want = append(want, ids[filmKey(f.Title, f.Year)])
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO watchlist (username, film_id) SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, username, want); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE accounts SET imported_at = $1 WHERE username = $2`, time.Now().Unix(), username)
		return err
	})
}

type LibraryFilm struct {
	Film
	Rating float64
	Liked  bool
	Added  string
}

// Library returns a member's films, best first, without their overviews: whole
// libraries are large and free database plans meter what they send.
func (s *Store) Library(ctx context.Context, username string) ([]LibraryFilm, error) {
	return s.BestFilms(ctx, username, math.MaxInt32)
}

// BestFilms returns the start of a member's library.
func (s *Store) BestFilms(ctx context.Context, username string, limit int) ([]LibraryFilm, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+strings.Replace(filmCols, "f.overview", "''", 1)+`, l.rating, l.liked, l.added
		FROM library l JOIN films f ON f.id = l.film_id WHERE l.username = $1 ORDER BY l.rating DESC, l.liked DESC, f.title LIMIT $2`, username, limit)
	return collect(rows, err, func(r *sql.Rows) (l LibraryFilm, err error) {
		var x filmScan
		err = r.Scan(append(x.dest(), &l.Rating, &l.Liked, &l.Added)...)
		l.Film = x.film()
		return l, err
	})
}

// JumbleFilm picks a film from a member's library for others to guess. It chooses
// at random but leans towards well-known ones, and leaves out titles that are too
// long, too short or not in letters. Nothing else of the library is fetched.
func (s *Store) JumbleFilm(ctx context.Context, username string, skip []int64) (l LibraryFilm, ok bool, err error) {
	if skip == nil {
		skip = []int64{}
	}
	var x filmScan
	err = s.db.QueryRowContext(ctx, `SELECT `+filmCols+`, l.rating, l.liked, l.added FROM library l JOIN films f ON f.id = l.film_id
		WHERE l.username = $1 AND f.state = 1 AND f.title ~ '[[:alpha:]]{4}' AND char_length(f.title) <= 40 AND f.id <> ALL($2)
		ORDER BY ln(1 - random()) / power(ln(f.votes + 3), 3) DESC LIMIT 1`, username, skip).
		Scan(append(x.dest(), &l.Rating, &l.Liked, &l.Added)...)
	if errors.Is(err, sql.ErrNoRows) {
		return l, false, nil
	}
	l.Film = x.film()
	return l, err == nil, err
}

type LogEntry struct {
	Film
	Watched  string
	Logged   time.Time
	Rating   float64
	Rewatch  bool
	Liked    bool
	Review   string
	Spoilers bool
	Link     string
}

func (s *Store) CountEntries(ctx context.Context, username, since string) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE username = $1 AND watched >= $2`, username, since).Scan(&n)
	return n, err
}

type EntryFilter struct {
	Since       string // earliest watched date, YYYY-MM-DD
	ReviewsOnly bool
	Limit       int // 0 means all
}

// Entries returns a member's log, newest first.
func (s *Store) Entries(ctx context.Context, username string, o EntryFilter) ([]LogEntry, error) {
	q := `SELECT ` + filmCols + `, e.watched, e.logged_at, e.rating, e.rewatch, e.liked, e.review, e.spoilers, e.link
		FROM entries e JOIN films f ON f.id = e.film_id WHERE e.username = $1 AND e.watched >= $2`
	if o.ReviewsOnly {
		q += ` AND e.review <> '' ORDER BY e.logged_at DESC`
	} else {
		q += ` ORDER BY e.watched DESC, e.logged_at DESC`
	}
	if o.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, o.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, username, o.Since)
	return collect(rows, err, func(r *sql.Rows) (e LogEntry, err error) {
		var x filmScan
		var logged int64
		err = r.Scan(append(x.dest(), &e.Watched, &logged, &e.Rating, &e.Rewatch, &e.Liked, &e.Review, &e.Spoilers, &e.Link)...)
		e.Film, e.Logged = x.film(), time.Unix(logged, 0)
		return e, err
	})
}

func (s *Store) Watchlist(ctx context.Context, username string) ([]Film, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+filmCols+` FROM watchlist w JOIN films f ON f.id = w.film_id
		WHERE w.username = $1 ORDER BY f.title`, username)
	return collect(rows, err, scanFilm)
}

func (s *Store) Film(ctx context.Context, id int64) (Film, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+filmCols+` FROM films f WHERE f.id = $1`, id)
	films, err := collect(rows, err, scanFilm)
	if err != nil {
		return Film{}, err
	}
	if len(films) == 0 {
		return Film{}, sql.ErrNoRows
	}
	return films[0], nil
}

// SearchFilm finds a known film by title, preferring exact, then prefix, then
// contains matches, and the most watched within each.
func (s *Store) SearchFilm(ctx context.Context, title string, year int) (Film, bool, error) {
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(title)
	rows, err := s.db.QueryContext(ctx, `SELECT `+filmCols+` FROM films f
		WHERE f.title ILIKE $1 ESCAPE '\' AND ($2 = 0 OR f.year = $2)
		ORDER BY f.title ILIKE $3 ESCAPE '\' DESC, f.title ILIKE $4 ESCAPE '\' DESC,
			(SELECT COUNT(*) FROM library l WHERE l.film_id = f.id) DESC, f.votes DESC, f.id LIMIT 1`,
		"%"+esc+"%", year, esc, esc+"%")
	films, err := collect(rows, err, scanFilm)
	if err != nil || len(films) == 0 {
		return Film{}, false, err
	}
	return films[0], true, nil
}

type Watcher struct {
	User
	Rating float64
	Liked  bool
}

func (s *Store) WatchersInGuild(ctx context.Context, guildID string, filmID int64) ([]Watcher, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.discord_id, u.username, l.rating, l.liked
		FROM library l JOIN users u USING (username) JOIN guild_users g USING (discord_id)
		WHERE g.guild_id = $1 AND l.film_id = $2 ORDER BY l.rating DESC, l.liked DESC, u.username`, guildID, filmID)
	return collect(rows, err, func(r *sql.Rows) (w Watcher, err error) {
		return w, r.Scan(&w.DiscordID, &w.Username, &w.Rating, &w.Liked)
	})
}

// plain is SQL that strips accents and case, so "agnes varda" finds Agnès Varda.
func plain(expr string) string {
	return `lower(regexp_replace(normalize(` + expr + `, NFD), '[\u0300-\u036f]', '', 'g'))`
}

// DirectorInGuild finds a director by name among the films a server's members
// have seen, preferring the full name, then whole words, then the most watched.
func (s *Store) DirectorInGuild(ctx context.Context, guildID, name string) (string, bool, error) {
	rows, err := s.db.QueryContext(ctx, `WITH d AS (
			SELECT x.name, `+plain("x.name")+` AS p, `+plain("$2::text")+` AS q, COUNT(*) AS n
			FROM guild_users g JOIN users u USING (discord_id) JOIN library l USING (username) JOIN films f ON f.id = l.film_id
			CROSS JOIN LATERAL unnest(string_to_array(f.directors, $3)) x(name)
			WHERE g.guild_id = $1 GROUP BY x.name
		)
		SELECT name FROM d WHERE strpos(p, q) > 0
		ORDER BY p = q DESC, strpos(' ' || p || ' ', ' ' || q || ' ') > 0 DESC, n DESC, name LIMIT 1`, guildID, strings.TrimSpace(name), listSep)
	names, err := collect(rows, err, scanString)
	if err != nil || len(names) == 0 {
		return "", false, err
	}
	return names[0], true, nil
}

type DirectorFan struct {
	DiscordID string
	Films     int
	Avg       float64 // of the films they rated, 0 if none
}

type DirectorFilm struct {
	Film
	Watchers int
	Avg      float64
}

// DirectorFans lists who in a server has seen a director's films, and which films.
func (s *Store) DirectorFans(ctx context.Context, guildID, director string) ([]DirectorFan, []DirectorFilm, error) {
	const from = ` COUNT(*), COALESCE(AVG(l.rating) FILTER (WHERE l.rating > 0), 0)
		FROM guild_users g JOIN users u USING (discord_id) JOIN library l USING (username) JOIN films f ON f.id = l.film_id
		WHERE g.guild_id = $1 AND $2 = ANY(string_to_array(f.directors, $3)) `
	rows, err := s.db.QueryContext(ctx, `SELECT u.discord_id,`+from+`GROUP BY u.discord_id ORDER BY 2 DESC, 3 DESC, 1`, guildID, director, listSep)
	fans, err := collect(rows, err, func(r *sql.Rows) (x DirectorFan, err error) {
		return x, r.Scan(&x.DiscordID, &x.Films, &x.Avg)
	})
	if err != nil {
		return nil, nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT f.title, f.year, f.poster,`+from+`GROUP BY f.id ORDER BY 4 DESC, 5 DESC, f.title`, guildID, director, listSep)
	films, err := collect(rows, err, func(r *sql.Rows) (x DirectorFilm, err error) {
		return x, r.Scan(&x.Title, &x.Year, &x.Poster, &x.Watchers, &x.Avg)
	})
	return fans, films, err
}

// Common is what two members have in common in one kind of thing, such as directors.
type Common struct {
	Items  int     // how many this member has
	Shared int     // how many of them the viewer has too
	Own    float64 // points this member scores against themselves, the most possible
	Both   float64 // points for the shared ones
}

// Overlap is how one member's taste meets the viewer's. The keys are "films",
// "directors", "genres" and "countries".
type Overlap struct {
	Username    string
	All, Recent map[string]Common
}

// Overlaps compares an account with others inside the database, which avoids
// fetching every library. The result includes the account itself.
//
// Everyone's films are ranked by rating and like, and their directors, genres and
// countries by number of films. Each thing two members share scores points by the
// lower of its two ranks, so a favourite of both counts most. Films score less the
// further apart the ratings are: nothing from two stars, and half if either gave
// none. This is done for all films and again for those watched since recent.
func (s *Store) Overlaps(ctx context.Context, username string, others []string, recent string) (map[string]*Overlap, error) {
	const points = `(1 + 300.0 / (%s + 9))` // 31 for first place, 17 for tenth, 4 for hundredth
	rows, err := s.db.QueryContext(ctx, `
		WITH logged AS (
			SELECT FALSE AS recent, username, film_id, rating, liked FROM library WHERE username = ANY($2)
			UNION ALL
			(SELECT DISTINCT ON (username, film_id) TRUE, username, film_id, rating, liked FROM entries
			WHERE username = ANY($2) AND watched >= $3 ORDER BY username, film_id, watched DESC, logged_at DESC)
		), items AS (
			SELECT recent, 'films' AS kind, username, film_id::text AS item, rating,
				rating + CASE WHEN liked THEN 0.25 ELSE 0 END AS score
			FROM logged
			UNION ALL
			SELECT l.recent, k.kind, l.username, i.item, 0, COUNT(*)
			FROM logged l JOIN films f ON f.id = l.film_id
			CROSS JOIN LATERAL (VALUES ('directors', f.directors), ('genres', f.genres), ('countries', f.countries)) k(kind, list)
			CROSS JOIN LATERAL unnest(string_to_array(k.list, $4)) i(item)
			GROUP BY 1, 2, 3, 4
		), ranked AS (
			-- Counting up to and including equals gives ties their lowest place, so a
			-- long tail of directors seen once does not pass for favourites.
			SELECT *, COUNT(*) OVER (PARTITION BY recent, kind, username ORDER BY score DESC) AS place FROM items
		), beside AS (
			-- The viewer's row for the same thing. A self-join would read better, but
			-- Postgres misjudges its size and takes 50 times as long.
			SELECT *, MAX(place) FILTER (WHERE username = $1) OVER same AS my_place,
				MAX(rating) FILTER (WHERE username = $1) OVER same AS my_rating
			FROM ranked WINDOW same AS (PARTITION BY recent, kind, item)
		)
		SELECT recent, kind, username, COUNT(*), SUM(`+fmt.Sprintf(points, "place")+`)::float8, COUNT(my_place),
			COALESCE(SUM(`+fmt.Sprintf(points, "GREATEST(place, my_place)")+` * CASE
				WHEN kind <> 'films' THEN 1
				WHEN rating > 0 AND my_rating > 0 THEN GREATEST(0, 1 - ABS(rating - my_rating) / 2)
				ELSE 0.5 END) FILTER (WHERE my_place IS NOT NULL), 0)::float8
		FROM beside GROUP BY recent, kind, username`,
		username, append([]string{username}, others...), recent, listSep)
	type row struct {
		recent     bool
		kind, name string
		Common
	}
	list, err := collect(rows, err, func(r *sql.Rows) (x row, err error) {
		return x, r.Scan(&x.recent, &x.kind, &x.name, &x.Items, &x.Own, &x.Shared, &x.Both)
	})
	if err != nil {
		return nil, err
	}
	out := map[string]*Overlap{}
	for _, x := range list {
		o := out[x.name]
		if o == nil {
			o = &Overlap{x.name, map[string]Common{}, map[string]Common{}}
			out[x.name] = o
		}
		if x.recent {
			o.Recent[x.kind] = x.Common
		} else {
			o.All[x.kind] = x.Common
		}
	}
	return out, nil
}

type Standing struct {
	User
	Films, Minutes int
}

// Leaderboard ranks a server's members by films seen, or by films logged since a
// date when one is given.
func (s *Store) Leaderboard(ctx context.Context, guildID, since string) ([]Standing, error) {
	src := `library x`
	args := []any{guildID}
	if since != "" {
		src = `(SELECT username, film_id FROM entries WHERE watched >= $2) x`
		args = append(args, since)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT u.discord_id, u.username, COUNT(*), COALESCE(SUM(f.runtime), 0)
		FROM `+src+` JOIN films f ON f.id = x.film_id JOIN users u ON u.username = x.username
		JOIN guild_users g ON g.discord_id = u.discord_id
		WHERE g.guild_id = $1 GROUP BY u.discord_id ORDER BY 3 DESC, u.username`, args...)
	return collect(rows, err, func(r *sql.Rows) (t Standing, err error) {
		return t, r.Scan(&t.DiscordID, &t.Username, &t.Films, &t.Minutes)
	})
}

// ---- metadata queue ----

// Metadata is fetched again after this long, mostly for the vote counts, which
// grow fastest in a film's first year or two.
const (
	recentMetaAge = 7 * 24 * time.Hour
	metaAge       = 90 * 24 * time.Hour
)

// QueuedFilm is one whose metadata is missing or old.
type QueuedFilm struct {
	Film
	Sure bool // the TMDB ID came from Letterboxd, not from a search
}

// FilmsToFetch lists films to get metadata for, the most urgent first.
func (s *Store) FilmsToFetch(ctx context.Context, limit int) ([]QueuedFilm, error) {
	// Films from feeds are newest and most visible, so they go first. Films that
	// have been fetched before can wait.
	now := time.Now()
	rows, err := s.db.QueryContext(ctx, `SELECT `+filmCols+`, f.tmdb_sure FROM films f
		WHERE f.state = 0 OR (f.state = 1 AND f.countries IS NULL)
			OR f.fetched_at < CASE WHEN f.year >= $2 THEN $3::bigint ELSE $4::bigint END
		ORDER BY f.state, f.tmdb_id > 0 DESC, f.id LIMIT $1`,
		limit, now.Year()-1, now.Add(-recentMetaAge).Unix(), now.Add(-metaAge).Unix())
	return collect(rows, err, func(r *sql.Rows) (q QueuedFilm, err error) {
		var x filmScan
		err = r.Scan(append(x.dest(), &q.Sure)...)
		q.Film = x.film()
		return q, err
	})
}

// SaveMeta stores TMDB details; nil marks the film as not found, or leaves it as
// it is if it already had details.
func (s *Store) SaveMeta(ctx context.Context, filmID int64, d *tmdb.Details) error {
	now := time.Now().Unix()
	if d == nil {
		_, err := s.db.ExecContext(ctx, `UPDATE films SET state = CASE WHEN state = 1 THEN 1 ELSE 2 END,
			countries = COALESCE(countries, ''), backdrop = COALESCE(backdrop, ''), fetched_at = $2 WHERE id = $1`, filmID, now)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE films SET state = 1, tmdb_id = $1, tmdb_type = $2, poster = $3, genres = $4,
		directors = $5, actors = $6, overview = $7, runtime = $8, votes = $9, countries = $10, backdrop = $11, fetched_at = $12 WHERE id = $13`,
		d.ID, d.Type, d.Poster, strings.Join(d.Genres, listSep), strings.Join(d.Directors, listSep),
		strings.Join(d.Actors, listSep), d.Overview, d.Runtime, d.Votes, strings.Join(d.Countries, listSep), d.Backdrop, now, filmID)
	return err
}

// ---- dashboard ----

// GuildsOff lists the servers the bot is turned off in: their names by ID.
func (s *Store) GuildsOff(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT guild_id, name FROM guilds_off`)
	out := map[string]string{}
	_, err = collect(rows, err, func(r *sql.Rows) (_ struct{}, err error) {
		var id, name string
		err = r.Scan(&id, &name)
		out[id] = name
		return
	})
	return out, err
}

func (s *Store) SetGuildOff(ctx context.Context, guildID, name string, off bool) error {
	q, args := `DELETE FROM guilds_off WHERE guild_id = $1`, []any{guildID}
	if off {
		q, args = `INSERT INTO guilds_off (guild_id, name) VALUES ($1, $2) ON CONFLICT (guild_id) DO UPDATE SET name = excluded.name`, []any{guildID, name}
	}
	_, err := s.db.ExecContext(ctx, q, args...)
	return err
}

// ---- feeds ----

type GuildFeed struct {
	GuildID string
	Channel string
	Mode    string // "all", "reviews" or "off"
	Role    string
}

func (s *Store) GuildFeed(ctx context.Context, guildID string) (GuildFeed, error) {
	g := GuildFeed{GuildID: guildID, Mode: "off"}
	err := s.db.QueryRowContext(ctx, `SELECT feed_channel, feed_mode, feed_role FROM guilds WHERE guild_id = $1`, guildID).
		Scan(&g.Channel, &g.Mode, &g.Role)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return g, err
}

func (s *Store) SetGuildFeed(ctx context.Context, g GuildFeed) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO guilds (guild_id, feed_channel, feed_mode, feed_role) VALUES ($1, $2, $3, $4)
		ON CONFLICT (guild_id) DO UPDATE SET feed_channel = excluded.feed_channel, feed_mode = excluded.feed_mode, feed_role = excluded.feed_role`,
		g.GuildID, g.Channel, g.Mode, g.Role)
	return err
}

// ToggleFollow returns whether follower now follows target in the server.
func (s *Store) ToggleFollow(ctx context.Context, guildID, follower, target string) (bool, error) {
	on := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM follows WHERE guild_id = $1 AND follower_id = $2 AND target_id = $3`, guildID, follower, target)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return err
		}
		on = true
		_, err = tx.ExecContext(ctx, `INSERT INTO follows (guild_id, follower_id, target_id) VALUES ($1, $2, $3)`, guildID, follower, target)
		return err
	})
	return on, err
}

func (s *Store) Followers(ctx context.Context, guildID, target string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT follower_id FROM follows WHERE guild_id = $1 AND target_id = $2`, guildID, target)
	return collect(rows, err, scanString)
}

// Touch marks an account as checked when its feed could not be read, so that one
// broken account does not hold up the rest.
func (s *Store) Touch(ctx context.Context, username string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE accounts SET polled_at = $1 WHERE username = $2`, time.Now().Unix(), username)
	return err
}

// DuePolls lists accounts not checked within the interval, longest wait first.
func (s *Store) DuePolls(ctx context.Context, every time.Duration) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT username FROM accounts WHERE polled_at <= $1 ORDER BY polled_at`,
		time.Now().Add(-every).Unix())
	return collect(rows, err, scanString)
}
