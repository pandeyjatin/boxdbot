# Privacy Policy for boxdbot

**Last Updated:** December 30, 2026

This Privacy Policy explains what data **boxdbot** (the "Bot") collects, how it is used and stored, and how you can control or delete your data.

---

## 1. Data We Collect and Store

### A. User Data (When You Link or Import)
When you link your Letterboxd account (`/link`) or upload an export (`/import`), the Bot stores:

- **Discord User ID** and your linked **Letterboxd username**.
- **Film & Diary Data:** Watched films, ratings, likes, reviews, diary dates, and watchlist entries retrieved from your public Letterboxd RSS feed (`letterboxd.com/<username>/rss/`) and/or your uploaded Letterboxd export ZIP.
- **User Preferences:** Your feed visibility setting (`/announce on|off`) and any `/follow` subscriptions you configure.

**What we explicitly do NOT read from exports:** When you upload a Letterboxd export ZIP via `/import`, the Bot reads only your username from the profile file. **It does not read, store, or process the email address** contained in your export.

### B. Server (Guild) Data
When the Bot is added to a Discord server or configured by server administrators, it stores:

- **Server (Guild) ID**, configured feed **Channel ID**, optional ping **Role ID**, and feed mode (`all`, `reviews`, or `off`).
- **Operational Status:** Whether the Bot has been turned off for that server via the owner dashboard.

### C. Message Content (Transient Processing Only)
The Bot uses Discord's **Message Content Intent** solely to:

- Detect and execute prefix commands (e.g., `b.profile` or a custom `PREFIX`).
- Detect guesses in the `jumble` trivia game.
- Optionally delete Letterboxd export ZIP files accidentally posted in public channels (if the server has granted the **Manage Messages** permission).

**Message content is not permanently logged or stored in our database.**

### D. Owner Dashboard Metrics
The Bot owner has access to an authenticated `/dashboard` that displays a list of servers the Bot is in, along with each server's total member count and number of linked boxdbot members, for moderation and operational management.

---

## 2. How We Use Your Data

We use the collected data strictly to provide the Bot's features:

- Fetching and updating your recent Letterboxd logs and reviews.
- Generating profiles, stats, leaderboards, taste comparisons, affinity scores, watchlists, and visual cards (icebergs, receipts, grids).
- Posting new logs/reviews to configured server feeds and sending `/follow` pings (unless you opt out via `/announce off`).
- Maintaining service stability and enforcing rate limits.

We **do not** sell, rent, or share your personal data with third parties for advertising or marketing purposes.

---

## 3. Third-Party Services

To operate, boxdbot interacts with the following third-party services:

- **Discord:** Platform hosting the Bot and delivering commands/events.
- **Letterboxd:** Source of public RSS feeds for linked usernames.
- **The Movie Database (TMDB):** Queried using film titles/identifiers to fetch metadata (genres, countries, cast, runtimes, posters, stills, and popularity). No personal Discord user data is sent to TMDB.
- **Supabase (PostgreSQL):** Stores the Bot's database (linked accounts, film logs, and server settings).
- **Render:** Hosts the Bot application (unless self-hosted by another operator).

Each third-party service processes data in accordance with its own privacy policy.

---

## 4. Data Retention and Deletion

- **Self-Service User Deletion:** You can delete your linked Letterboxd account and all associated user data at any time by running `/unlink` (or `b.unlink`) in Discord.
- **Opting Out of Feeds:** You can keep your logs out of server feeds without unlinking by running `/announce off`.
- **Server Data Deletion:** Server administrators can disable feeds with `/feed off` or remove the Bot from the server. When the Bot leaves a server via the owner dashboard, that server's settings are deleted. Note that if a server is disabled ("turned off") by the Bot owner, that disabled flag is retained to prevent abuse.

---

## 5. Self-Hosted Instances

**boxdbot** is open-source software. This Privacy Policy applies to the official hosted instance operated by the repository maintainer. If you use a self-hosted instance of boxdbot run by someone else, that operator is responsible for their own hosting, database, and privacy practices.

---

## 6. Security

We take reasonable technical measures to protect stored data, including authenticated database connections, rate-limiting on external requests, and password-protected, brute-force-limited access to the owner dashboard. However, no method of electronic storage or transmission is 100% secure.

---

## 7. Changes to This Policy

We may update this Privacy Policy periodically to reflect changes in the Bot's functionality or legal requirements. Any updates will be posted in the repository with a revised "Last Updated" date.

---

## 8. Contact

If you have questions about this Privacy Policy or need assistance with data deletion, please open an issue on GitHub:
<https://github.com/pandeyjatin/boxdbot>
