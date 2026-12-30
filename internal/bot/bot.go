// Package bot connects the Letterboxd data to Discord.
package bot

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"boxdbot/internal/config"
	"boxdbot/internal/letterboxd"
	"boxdbot/internal/store"
	"boxdbot/internal/tmdb"

	"github.com/bwmarrin/discordgo"
	"github.com/gorilla/websocket"
)

const (
	commandTimeout = 90 * time.Second
	cooldown       = 1500 * time.Millisecond
)

type Bot struct {
	cfg   config.Config
	store *store.Store
	lb    *letterboxd.Client
	tmdb  *tmdb.Client
	http  *http.Client
	dg    *discordgo.Session

	byName map[string]*command
	kick   chan struct{} // wakes the metadata worker
	bg     sync.WaitGroup

	// Discord calls the commands need, replaceable in tests.
	isMember     func(guildID, userID string) bool
	checkChannel func(guildID, channelID string) error
	send         func(channelID string, m *discordgo.MessageSend) (messageID string, err error)

	jumbles   jumbles
	life      context.Context // ends when the bot stops
	drawing   chan struct{}   // a slot for each picture being drawn
	importing chan struct{}   // and for each export being read, which can take a lot of memory

	// Answers kept in memory to spare the database. changed and forget clear them.
	users     cache[string, store.User]                // by Discord ID
	libraries cache[string, []store.LibraryFilm]       // by Letterboxd username
	overlap   cache[string, map[string]*store.Overlap] // by everyone compared
	met       cache[[2]string, struct{}]               // server and member, recorded in the database
	grids     cache[string, []byte]                    // by everything in the picture
	analytics cache[string, store.Analytics]           // by server, for the dashboard

	mu            sync.Mutex
	lastUse       map[string]time.Time // by Discord user
	windows       map[[2]string]window // by Discord user and quota
	dataDay       string               // the day dataFrom belongs to
	dataFrom      int64                // bytes the database had sent when it began
	dataWarned    bool
	lastFetch     map[string]time.Time // by Letterboxd username
	nextRequest   time.Time
	blockedUntil  time.Time
	members       map[[2]string]time.Time // confirmed memberships
	feeds         map[string][32]byte     // hash of each account's feed as last saved
	uses          map[store.Use]int       // commands not yet counted in the database
	serverRefresh map[string]time.Time    // when each server was last refreshed by hand
	off           map[string]string       // names of servers the bot is turned off in, by ID
}

func newBot(cfg config.Config, st *store.Store) *Bot {
	b := &Bot{
		cfg: cfg, store: st, lb: letterboxd.NewClient(), tmdb: tmdb.New(cfg.TMDBKey),
		http:   &http.Client{Timeout: 30 * time.Second},
		byName: map[string]*command{}, kick: make(chan struct{}, 1),
		windows: map[[2]string]window{},
		lastUse: map[string]time.Time{}, lastFetch: map[string]time.Time{}, members: map[[2]string]time.Time{},
		off:  map[string]string{},
		life: context.Background(), drawing: make(chan struct{}, 2), importing: make(chan struct{}, 1),
		feeds: map[string][32]byte{}, uses: map[store.Use]int{}, serverRefresh: map[string]time.Time{},

		users:     cache[string, store.User]{ttl: 5 * time.Minute, max: 1000},
		libraries: cache[string, []store.LibraryFilm]{ttl: 5 * time.Minute, max: 50_000, size: func(l []store.LibraryFilm) int { return len(l) + 1 }},
		overlap:   cache[string, map[string]*store.Overlap]{ttl: 5 * time.Minute, max: 5000, size: func(m map[string]*store.Overlap) int { return len(m) + 1 }},
		met:       cache[[2]string, struct{}]{ttl: time.Hour, max: 5000},
		grids:     cache[string, []byte]{ttl: 10 * time.Minute, max: 10 << 20, size: func(p []byte) int { return len(p) }},
		analytics: cache[string, store.Analytics]{ttl: time.Minute, max: 50},
		jumbles:   jumbles{active: map[string]*jumble{}, recent: map[string][]int64{}},
	}
	for _, c := range commands() {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if b.byName[n] != nil {
				panic("duplicate command name: " + n)
			}
			b.byName[n] = c
		}
	}
	return b
}

// Run connects to Discord and blocks until ctx ends. It adds the dashboard to web
// if there is a password for it.
func Run(ctx context.Context, cfg config.Config, st *store.Store, web *http.ServeMux) error {
	b := newBot(cfg, st)
	var err error
	if b.off, err = st.GuildsOff(ctx); err != nil {
		return err
	}
	dg, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return err
	}
	b.dg, b.life = dg, ctx
	b.isMember, b.checkChannel, b.send = b.discordIsMember, b.discordCheckChannel, b.discordSend
	dg.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages | discordgo.IntentMessageContent
	dg.AddHandler(func(_ *discordgo.Session, i *discordgo.InteractionCreate) { b.handleInteraction(ctx, i) })
	dg.AddHandler(func(_ *discordgo.Session, m *discordgo.MessageCreate) { b.handleMessage(ctx, m) })
	dg.AddHandler(func(*discordgo.Session, *discordgo.Ready) { b.showPresence() }) // each new connection starts without one
	dg.AddHandler(func(_ *discordgo.Session, g *discordgo.GuildDelete) { b.handleRemoval(ctx, g) })
	if cfg.DashboardPassword != "" {
		d := b.dashboard()
		web.Handle(dashboardURL, d)
		web.Handle(dashboardURL+"/", d)
	}
	if err := connect(ctx, dg.Open); err != nil {
		return err
	}
	defer dg.Close()

	var slash []*discordgo.ApplicationCommand
	for _, c := range commands() {
		slash = append(slash, c.slash())
	}
	if _, err := dg.ApplicationCommandBulkOverwrite(dg.State.User.ID, cfg.DevGuildID, slash); err != nil {
		// Commands registered by an earlier run keep working, as do prefix ones.
		slog.Error("registering slash commands", "err", err)
	}
	slog.Info("ready", "user", dg.State.User.Username, "commands", len(slash))
	if !b.tmdb.Enabled() {
		slog.Warn("TMDB_KEY is not set: iceberg, runtimes, genres and posters will be missing")
	}

	b.bg.Go(func() { b.pollLoop(ctx) })
	b.bg.Go(func() { b.metaLoop(ctx) })
	b.bg.Go(func() { b.presenceLoop(ctx) })
	b.bg.Go(func() {
		for sleep(ctx, time.Minute) {
			b.saveUses(ctx)
		}
	})
	<-ctx.Done()
	b.bg.Wait()
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	b.saveUses(last)
	return nil
}

// connect retries until Discord accepts the connection. Exiting instead would make
// a host restart the bot over and over, which Discord answers with longer blocks.
func connect(ctx context.Context, open func() error) error {
	for wait := 15 * time.Second; ; wait = min(2*wait, 10*time.Minute) {
		err := open()
		if err == nil {
			return nil
		}
		var ce *websocket.CloseError
		if errors.As(err, &ce) {
			switch ce.Code {
			case 4004:
				return errors.New("Discord rejected DISCORD_TOKEN")
			case 4014:
				return errors.New("turn on Message Content Intent for the bot in the Discord developer portal")
			}
		}
		slog.Warn("connecting to Discord failed, will retry", "in", wait, "err", err)
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
	}
}

func (b *Bot) handleInteraction(ctx context.Context, i *discordgo.InteractionCreate) {
	if b.isOff(i.GuildID) { // Discord shows an error unless something answers
		err := b.dg.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{Content: "I'm turned off in this server.", Flags: discordgo.MessageFlagsEphemeral},
		})
		if err != nil {
			slog.Error("answering while off", "err", err)
		}
		return
	}
	if i.Type == discordgo.InteractionMessageComponent {
		b.handleClick(ctx, i)
		return
	}
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	cmd := b.byName[data.Name]
	if cmd == nil {
		return
	}
	user := i.User
	manager := false
	if i.Member != nil {
		user = i.Member.User
		manager = i.Member.Permissions&(discordgo.PermissionManageGuild|discordgo.PermissionAdministrator) != 0
	}
	args, file := slashArgs(data)
	b.respond(ctx, i, cmd, user.ID, args, file, manager)
}

// respond runs a command and answers an interaction with a new message.
func (b *Bot) respond(ctx context.Context, i *discordgo.InteractionCreate, cmd *command, userID string,
	args map[string]string, file *discordgo.MessageAttachment, manager bool) {
	var flags discordgo.MessageFlags
	if cmd.private {
		flags = discordgo.MessageFlagsEphemeral
	}
	// Discord wants an answer within three seconds, so acknowledge first.
	err := b.dg.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: flags},
	})
	if err != nil {
		slog.Error("acknowledging command", "command", cmd.name, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	r := b.execute(cmd, &call{ctx: ctx, guildID: i.GuildID, channelID: i.ChannelID, userID: userID, args: args, file: file}, func() bool { return manager })
	m, err := b.dg.InteractionResponseEdit(i.Interaction, r.edit())
	if err != nil {
		slog.Error("replying", "command", cmd.name, "err", err)
	} else if r.sent != nil {
		r.sent(m.ID)
	}
}

func (b *Bot) handleMessage(ctx context.Context, m *discordgo.MessageCreate) {
	if m.Author == nil || m.Author.Bot || m.WebhookID != "" || b.isOff(m.GuildID) {
		return
	}
	n := len(b.cfg.Prefix)
	if len(m.Content) <= n || !strings.EqualFold(m.Content[:n], b.cfg.Prefix) { // phones capitalise the first letter
		b.guess(m)
		return
	}
	body := m.Content[n:]
	if strings.TrimLeft(body, " \n\t") != body {
		return
	}
	words := strings.Fields(body)
	cmd := b.byName[strings.ToLower(words[0])]
	if cmd == nil {
		return // people start messages with a dot for other reasons
	}
	answer := func(r *reply) {
		msg := &discordgo.MessageSend{
			Content: r.text, Embeds: r.embeds(), Files: r.files(), Components: r.components(),
			AllowedMentions: noMentions(), Reference: m.SoftReference(),
		}
		id, err := b.send(m.ChannelID, msg)
		if err != nil {
			slog.Error("replying", "command", cmd.name, "err", err)
		} else if r.sent != nil {
			r.sent(id)
		}
	}
	if cmd.secret && m.GuildID != "" {
		text := "A Letterboxd export contains your email address, so please use `/import` instead, which only you can see, or send it to me in a DM."
		if len(m.Attachments) > 0 {
			if err := b.dg.ChannelMessageDelete(m.ChannelID, m.ID); err != nil {
				text += " **I couldn't delete your message, so delete it yourself now.**"
			} else {
				text += " I deleted your message."
			}
		}
		answer(&reply{text: text})
		return
	}
	args, err := parseArgs(cmd, words[1:])
	if err != nil {
		answer(&reply{text: err.Error() + " Usage: `" + cmd.usage(b.cfg.Prefix) + "`"})
		return
	}
	var file *discordgo.MessageAttachment
	if len(m.Attachments) > 0 {
		file = m.Attachments[0]
	}
	_ = b.dg.ChannelTyping(m.ChannelID)
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	answer(b.execute(cmd, &call{ctx: ctx, guildID: m.GuildID, channelID: m.ChannelID, userID: m.Author.ID, args: args, file: file}, func() bool {
		p, err := b.dg.UserChannelPermissions(m.Author.ID, m.ChannelID)
		return err == nil && p&(discordgo.PermissionManageGuild|discordgo.PermissionAdministrator) != 0
	}))
}

// execute applies the shared rules and always returns something to say.
func (b *Bot) execute(cmd *command, c *call, manager func() bool) *reply {
	if no := b.allow(c.userID); no != "" {
		return &reply{text: no}
	}
	switch {
	case cmd.guild && c.guildID == "":
		return &reply{text: "That command only works in a server."}
	case cmd.manage && !manager():
		return &reply{text: "You need the Manage Server permission for that."}
	case cmd.missing(c.args, c.file):
		return &reply{text: "Usage: `" + cmd.usage(b.cfg.Prefix) + "`"}
	}
	if cmd.quota.max > 0 {
		if no := b.take(c.userID, cmd.quota); no != "" {
			return &reply{text: no}
		}
	}
	if c.guildID != "" {
		if err := b.meet(c.ctx, c.guildID, c.userID); err != nil {
			slog.Error("recording member", "err", err)
		}
	}
	b.mu.Lock()
	b.uses[store.Use{Day: time.Now().UTC().Format(time.DateOnly), GuildID: c.guildID, Command: cmd.name}]++
	b.mu.Unlock()
	r := b.run(cmd, c)
	if r.failed && cmd.quota.refund {
		b.giveBack(c.userID, cmd.quota)
	}
	return r
}

// handleRemoval forgets a server the bot was removed from.
func (b *Bot) handleRemoval(ctx context.Context, g *discordgo.GuildDelete) {
	if g.Unavailable {
		return // an outage, not a removal
	}
	if err := b.store.ForgetGuild(ctx, g.ID); err != nil {
		slog.Error("forgetting server", "guild", g.ID, "err", err)
	}
	b.met.drop(func(k [2]string) bool { return k[0] == g.ID })
}

// saveUses adds the commands used since last time to the database, so that each
// command does not have to.
func (b *Bot) saveUses(ctx context.Context) {
	b.mu.Lock()
	uses := b.uses
	b.uses = map[store.Use]int{}
	b.mu.Unlock()
	if len(uses) == 0 {
		return
	}
	if err := b.store.CountUses(ctx, uses); err != nil {
		slog.Error("counting commands", "err", err)
		b.mu.Lock()
		defer b.mu.Unlock()
		for u, n := range uses { // try again next time
			b.uses[u] += n
		}
	}
}

// meet records that a member is in a server, unless that was done lately.
func (b *Bot) meet(ctx context.Context, guildID, userID string) error {
	_, err := b.met.get([2]string{guildID, userID}, func() (struct{}, error) {
		return struct{}{}, b.store.Meet(ctx, guildID, userID)
	})
	return err
}

// changed drops what is remembered about an account after its films changed.
// Comparisons involve several accounts, so all of those go.
func (b *Bot) changed(username string) {
	b.libraries.drop(func(k string) bool { return k == username })
	b.overlap.clear()
}

// forget drops what is remembered about a member whose link changed. Meeting an
// unlinked member records nothing, so that has to happen again too.
func (b *Bot) forget(userID, username string) {
	b.users.drop(func(k string) bool { return k == userID })
	b.met.drop(func(k [2]string) bool { return k[1] == userID })
	b.changed(username)
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.feeds, username)
}

// run turns whatever goes wrong in a command into a reply.
func (b *Bot) run(cmd *command, c *call) (r *reply) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("command panicked", "command", cmd.name, "panic", p, "stack", string(debug.Stack()))
			r = &reply{text: "Something went wrong on my side.", failed: true}
		}
	}()
	r, err := cmd.run(b, c)
	var ue userError
	switch {
	case errors.As(err, &ue):
		return &reply{text: ue.Error(), failed: true}
	case err != nil:
		slog.Error("command failed", "command", cmd.name, "err", err)
		return &reply{text: "Something went wrong on my side.", failed: true}
	}
	return r
}

func (r *reply) embeds() []*discordgo.MessageEmbed {
	if r.embed == nil {
		return nil
	}
	if r.embed.Color == 0 {
		r.embed.Color = green
	}
	return []*discordgo.MessageEmbed{r.embed}
}

func (r *reply) edit() *discordgo.WebhookEdit {
	e := &discordgo.WebhookEdit{Content: &r.text, AllowedMentions: noMentions(), Files: r.files()}
	if em := r.embeds(); em != nil {
		e.Embeds = &em
	}
	if c := r.components(); c != nil {
		e.Components = &c
	}
	return e
}

func (r *reply) files() []*discordgo.File {
	if r.image == nil {
		return nil
	}
	kind := http.DetectContentType(r.image)
	name := "boxdbot." + strings.TrimPrefix(kind, "image/")
	return []*discordgo.File{{Name: name, ContentType: kind, Reader: bytes.NewReader(r.image)}}
}

// ---- Discord lookups ----

func restCode(err error) int {
	var re *discordgo.RESTError
	if errors.As(err, &re) && re.Message != nil {
		return re.Message.Code
	}
	return 0
}

func (b *Bot) discordIsMember(guildID, userID string) bool {
	k := [2]string{guildID, userID}
	b.mu.Lock()
	fresh := time.Since(b.members[k]) < time.Hour
	b.mu.Unlock()
	if fresh {
		return true
	}
	if _, err := b.dg.GuildMember(guildID, userID); err != nil {
		if restCode(err) == discordgo.ErrCodeUnknownMember {
			if err := b.store.Leave(context.Background(), guildID, userID); err != nil {
				slog.Error("forgetting member", "err", err)
			}
			b.met.drop(func(x [2]string) bool { return x == k })
		}
		return false
	}
	b.mu.Lock()
	b.members[k] = time.Now()
	b.mu.Unlock()
	return true
}

func (b *Bot) discordCheckChannel(guildID, channelID string) error {
	ch, err := b.dg.State.Channel(channelID)
	if err != nil {
		ch, err = b.dg.Channel(channelID)
	}
	if err != nil || ch.GuildID != guildID {
		return sorry("I can't see that channel in this server.")
	}
	const need = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages | discordgo.PermissionEmbedLinks
	p, err := b.dg.UserChannelPermissions(b.dg.State.User.ID, channelID)
	if err != nil || p&need != need {
		return sorry("I need View Channel, Send Messages and Embed Links in <#%s>.", channelID)
	}
	return nil
}

func (b *Bot) discordSend(channelID string, m *discordgo.MessageSend) (string, error) {
	sent, err := b.dg.ChannelMessageSendComplex(channelID, m)
	if err != nil {
		return "", err
	}
	return sent.ID, nil
}

// edit replaces a message the bot sent earlier.
func (b *Bot) edit(channelID, messageID string, r *reply) {
	embeds, components := r.embeds(), r.components()
	if components == nil {
		components = []discordgo.MessageComponent{} // nil would leave the old buttons
	}
	_, err := b.dg.ChannelMessageEditComplex(&discordgo.MessageEdit{
		Channel: channelID, ID: messageID, Content: &r.text, Embeds: &embeds, Components: &components, AllowedMentions: noMentions()})
	if err != nil {
		slog.Error("editing message", "err", err)
	}
}
