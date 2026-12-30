package store

import (
	"context"
	"database/sql"
	"time"
)

// Analytics is what the owner's dashboard shows. "Recent" means the last 30 days,
// and days and weeks are in UTC.
type Analytics struct {
	Users       int // linked Discord users
	RecentUsers int // whose account was linked recently
	Imported    int // with a full history
	Active      int // who logged something recently

	Films       int // different films
	Seen        int // films seen, counting each member's
	Logs        int
	RecentLogs  int
	Reviews     int
	CountedFrom time.Time // the first day with a counted command, zero if none

	Weeks    []Count // diary logs per week, oldest first
	Days     []Count // commands per day, oldest first
	Commands []Count // most used recently
	Popular  []Count // films seen by most members

	Linked map[string]int // linked members by server
	Uses   map[string]int // recent commands by server; "" is direct messages
}

type Count struct {
	Name string
	Day  time.Time
	N    int
}

const (
	recentEpoch = `extract(epoch FROM now() - interval '30 days')::bigint`
	today       = `(now() AT TIME ZONE 'utc')::date`
	thisWeek    = `date_trunc('week', now() AT TIME ZONE 'utc')`

	// Everything, or one server's share if $1 is its ID.
	inScope = `WITH
		people AS (SELECT * FROM users WHERE $1::text = '' OR discord_id IN (SELECT discord_id FROM guild_users WHERE guild_id = $1)),
		lib AS (SELECT * FROM library WHERE username IN (SELECT username FROM people)),
		logs AS (SELECT * FROM entries WHERE username IN (SELECT username FROM people)),
		used AS (SELECT * FROM usage WHERE $1 = '' OR guild_id = $1) `
)

// Use is a command used in a server ("" for direct messages) on a day in UTC. It
// does not say who used it.
type Use struct{ Day, GuildID, Command string }

// CountUses adds to the number of times commands were used.
func (s *Store) CountUses(ctx context.Context, uses map[Use]int) error {
	var days, guilds, commands []string
	var counts []int64
	for u, n := range uses {
		days, guilds, commands, counts = append(days, u.Day), append(guilds, u.GuildID), append(commands, u.Command), append(counts, int64(n))
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO usage (day, guild_id, command, uses)
		SELECT day::date, guild_id, command, uses FROM unnest($1::text[], $2::text[], $3::text[], $4::bigint[]) AS x(day, guild_id, command, uses)
		ORDER BY 1, 2, 3 -- the same order everywhere, so two copies of the bot cannot deadlock
		ON CONFLICT (day, guild_id, command) DO UPDATE SET uses = usage.uses + excluded.uses`, days, guilds, commands, counts)
	return err
}

// Analytics covers everything, or only one server if guildID is not empty: the
// linked members the bot has met there and the commands used there. Linked and
// Uses always cover every server.
func (s *Store) Analytics(ctx context.Context, guildID string) (Analytics, error) {
	a := Analytics{Linked: map[string]int{}, Uses: map[string]int{}}
	var from sql.NullTime
	err := s.db.QueryRowContext(ctx, inScope+`SELECT
		(SELECT count(*) FROM people),
		(SELECT count(*) FROM people JOIN accounts USING (username) WHERE linked_at >= `+recentEpoch+`),
		(SELECT count(*) FROM people JOIN accounts USING (username) WHERE imported_at > 0),
		(SELECT count(*) FROM people u WHERE EXISTS (SELECT 1 FROM entries e WHERE e.username = u.username AND e.logged_at >= `+recentEpoch+`)),
		(SELECT count(DISTINCT film_id) FROM lib),
		(SELECT count(*) FROM lib),
		e.logs, e.recent, e.reviews,
		(SELECT min(day) FROM usage)
		FROM (SELECT count(*) logs, count(*) FILTER (WHERE logged_at >= `+recentEpoch+`) recent, count(*) FILTER (WHERE review <> '') reviews FROM logs) e`, guildID).
		Scan(&a.Users, &a.RecentUsers, &a.Imported, &a.Active, &a.Films, &a.Seen, &a.Logs, &a.RecentLogs, &a.Reviews, &from)
	if err != nil {
		return a, err
	}
	a.CountedFrom = from.Time

	for _, q := range []struct {
		into *[]Count
		sql  string
	}{
		{&a.Weeks, `SELECT '', w, count(e.id)
			FROM generate_series(` + thisWeek + ` - interval '11 weeks', ` + thisWeek + `, interval '1 week') w
			LEFT JOIN logs e ON e.logged_at >= extract(epoch FROM w)::bigint AND e.logged_at < extract(epoch FROM w + interval '1 week')::bigint
			GROUP BY w ORDER BY w`},
		{&a.Days, `SELECT '', d, COALESCE(sum(uses), 0)
			FROM generate_series(` + today + ` - 29, ` + today + `, interval '1 day') d LEFT JOIN used ON day = d::date
			GROUP BY d ORDER BY d`},
		{&a.Commands, `SELECT command, now(), sum(uses) FROM used WHERE day > ` + today + ` - 30 GROUP BY command ORDER BY 3 DESC, 1 LIMIT 8`},
		{&a.Popular, `SELECT f.title || CASE WHEN f.year > 0 THEN ' (' || f.year || ')' ELSE '' END, now(), n
			FROM (SELECT film_id, count(*) n FROM lib GROUP BY film_id) l JOIN films f ON f.id = film_id
			ORDER BY n DESC, f.votes DESC, f.title LIMIT 8`},
	} {
		rows, err := s.db.QueryContext(ctx, inScope+q.sql, guildID)
		if *q.into, err = collect(rows, err, func(r *sql.Rows) (c Count, err error) { return c, r.Scan(&c.Name, &c.Day, &c.N) }); err != nil {
			return a, err
		}
	}
	for _, q := range []struct {
		into map[string]int
		sql  string
	}{
		{a.Linked, `SELECT guild_id, count(*) FROM guild_users GROUP BY guild_id`},
		{a.Uses, `SELECT guild_id, sum(uses) FROM usage WHERE day > ` + today + ` - 30 GROUP BY guild_id`},
	} {
		rows, err := s.db.QueryContext(ctx, q.sql)
		counts, err := collect(rows, err, func(r *sql.Rows) (c Count, err error) { return c, r.Scan(&c.Name, &c.N) })
		if err != nil {
			return a, err
		}
		for _, c := range counts {
			q.into[c.Name] = c.N
		}
	}
	return a, nil
}
