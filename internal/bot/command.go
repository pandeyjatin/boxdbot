package bot

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"boxdbot/internal/store"

	"github.com/bwmarrin/discordgo"
)

type optKind int

const (
	optUser optKind = iota
	optText         // takes every word nothing else claims
	optInt
	optChoice
	optChannel
	optRole
	optFile
)

type option struct {
	name, desc string
	kind       optKind
	required   bool
	choices    []string
	min, max   int
}

// command is defined once and served both as /name and .name.
type command struct {
	name    string
	aliases []string
	desc    string
	opts    []option
	guild   bool  // only works in a server
	manage  bool  // needs Manage Server
	private bool  // slash replies are visible only to the caller
	secret  bool  // prefix form is refused in servers, see handleMessage
	quota   quota // on top of the one for every command
	run     func(*Bot, *call) (*reply, error)
	// click handles the command's buttons. Without it they run the command again.
	click func(b *Bot, ctx context.Context, i *discordgo.InteractionCreate, cmd *command, userID string, args map[string]string)
}

func (c *command) usage(prefix string) string {
	var b strings.Builder
	b.WriteString(prefix + c.name)
	for _, o := range c.opts {
		s := o.name
		if o.kind == optChoice {
			s = strings.Join(o.choices, "|")
		} else if o.kind == optUser {
			s = "@user"
		}
		if o.required {
			fmt.Fprintf(&b, " <%s>", s)
		} else {
			fmt.Fprintf(&b, " [%s]", s)
		}
	}
	return b.String()
}

// call is one use of a command, whichever way it arrived.
type call struct {
	ctx       context.Context
	guildID   string
	channelID string
	userID    string
	args      map[string]string
	file      *discordgo.MessageAttachment
}

func (c *call) int(name string, def int) int {
	if n, err := strconv.Atoi(c.args[name]); err == nil {
		return n
	}
	return def
}

func (c *call) or(name, def string) string {
	if v := c.args[name]; v != "" {
		return v
	}
	return def
}

type reply struct {
	text    string
	embed   *discordgo.MessageEmbed
	image   []byte
	buttons [][]button // rows
	failed  bool       // text says what went wrong
	sent    func(messageID string)
}

// userError is a message meant for the person who ran the command.
type userError string

func (e userError) Error() string { return string(e) }

func sorry(format string, a ...any) error { return userError(fmt.Sprintf(format, a...)) }

// noMentions stops text from films or reviews pinging anyone.
func noMentions() *discordgo.MessageAllowedMentions {
	return &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}
}

var (
	userRe      = regexp.MustCompile(`^<@!?(\d+)>$`)
	roleRe      = regexp.MustCompile(`^<@&(\d+)>$`)
	sixMonthsRe = regexp.MustCompile(`(?i)\b6 ?(?:months?|mo?)\b`)
	channelRe   = regexp.MustCompile(`^<#(\d+)>$`)
)

// parseArgs assigns the words of a prefix command to its options by shape, so
// order does not matter: ".receipt @sam month" and ".receipt month @sam" agree.
func parseArgs(c *command, words []string) (map[string]string, error) {
	args := map[string]string{}
	claim := func(kind optKind, val string, ok func(option) bool) bool {
		for _, o := range c.opts {
			if o.kind == kind && args[o.name] == "" && (ok == nil || ok(o)) {
				args[o.name] = val
				return true
			}
		}
		return false
	}
	for _, o := range c.opts {
		if slices.Contains(o.choices, "6months") {
			words = strings.Fields(sixMonthsRe.ReplaceAllString(strings.Join(words, " "), "6months"))
		}
	}
	var rest []string
	for _, w := range words {
		low := strings.ToLower(w)
		n, numErr := strconv.Atoi(w)
		switch {
		case matches(userRe, w) && claim(optUser, userRe.FindStringSubmatch(w)[1], nil):
		case matches(roleRe, w) && claim(optRole, roleRe.FindStringSubmatch(w)[1], nil):
		case matches(channelRe, w) && claim(optChannel, channelRe.FindStringSubmatch(w)[1], nil):
		case claim(optChoice, low, func(o option) bool { return slices.Contains(o.choices, low) }):
		case numErr == nil && claim(optInt, w, func(o option) bool { return n >= o.min && n <= o.max }):
		default:
			rest = append(rest, w)
		}
	}
	if len(rest) > 0 && !claim(optText, strings.Join(rest, " "), nil) {
		return nil, sorry("I didn't understand `%s`.", strings.ReplaceAll(strings.Join(rest, " "), "`", ""))
	}
	return args, nil
}

func matches(re *regexp.Regexp, s string) bool { return re.MatchString(s) }

func (c *command) missing(args map[string]string, file *discordgo.MessageAttachment) bool {
	for _, o := range c.opts {
		if o.required && ((o.kind == optFile && file == nil) || (o.kind != optFile && args[o.name] == "")) {
			return true
		}
	}
	return false
}

func (c *command) slash() *discordgo.ApplicationCommand {
	contexts := []discordgo.InteractionContextType{discordgo.InteractionContextGuild}
	if !c.guild {
		contexts = append(contexts, discordgo.InteractionContextBotDM)
	}
	ac := &discordgo.ApplicationCommand{Name: c.name, Description: c.desc, Contexts: &contexts}
	if c.manage {
		p := int64(discordgo.PermissionManageGuild)
		ac.DefaultMemberPermissions = &p
	}
	types := map[optKind]discordgo.ApplicationCommandOptionType{
		optUser: discordgo.ApplicationCommandOptionUser, optText: discordgo.ApplicationCommandOptionString,
		optInt: discordgo.ApplicationCommandOptionInteger, optChoice: discordgo.ApplicationCommandOptionString,
		optChannel: discordgo.ApplicationCommandOptionChannel, optRole: discordgo.ApplicationCommandOptionRole,
		optFile: discordgo.ApplicationCommandOptionAttachment,
	}
	for _, o := range c.opts {
		so := &discordgo.ApplicationCommandOption{Type: types[o.kind], Name: o.name, Description: o.desc, Required: o.required}
		switch o.kind {
		case optInt:
			lo := float64(o.min)
			so.MinValue, so.MaxValue = &lo, float64(o.max)
		case optChannel:
			so.ChannelTypes = []discordgo.ChannelType{discordgo.ChannelTypeGuildText, discordgo.ChannelTypeGuildNews}
		case optChoice:
			for _, v := range o.choices {
				so.Choices = append(so.Choices, &discordgo.ApplicationCommandOptionChoice{Name: v, Value: v})
			}
		}
		ac.Options = append(ac.Options, so)
	}
	return ac
}

// slashArgs flattens interaction options; users, roles and channels become IDs.
func slashArgs(d discordgo.ApplicationCommandInteractionData) (map[string]string, *discordgo.MessageAttachment) {
	args := map[string]string{}
	var file *discordgo.MessageAttachment
	for _, o := range d.Options {
		switch v := o.Value.(type) {
		case string:
			if o.Type == discordgo.ApplicationCommandOptionAttachment {
				if d.Resolved != nil {
					file = d.Resolved.Attachments[v]
				}
				continue
			}
			args[o.Name] = v
		case float64:
			args[o.Name] = strconv.Itoa(int(v))
		}
	}
	return args, file
}

// member returns the account of the "user" option, or of the caller without one.
func (b *Bot) member(c *call) (store.User, error) {
	id := c.args["user"]
	if id == "" || id == c.userID {
		u, err := b.user(c.ctx, c.userID)
		if errors.Is(err, store.ErrNotLinked) {
			return u, sorry("You haven't linked a Letterboxd account yet. Use `/link` or `%slink <username>`.", b.cfg.Prefix)
		}
		return u, err
	}
	// Who is linked to what is only shared among people in the same server.
	if c.guildID == "" || !b.isMember(c.guildID, id) {
		return store.User{}, sorry("I can only look up people in this server.")
	}
	u, err := b.user(c.ctx, id)
	if errors.Is(err, store.ErrNotLinked) {
		return u, sorry("<@%s> hasn't linked a Letterboxd account.", id)
	}
	if err != nil {
		return u, err
	}
	return u, b.meet(c.ctx, c.guildID, id)
}

func (b *Bot) user(ctx context.Context, discordID string) (store.User, error) {
	return b.users.get(discordID, func() (store.User, error) { return b.store.User(ctx, discordID) })
}
