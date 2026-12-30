package bot

import (
	"context"
	"log/slog"
	"net/url"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// button runs its command again with other arguments and shows the result in the
// same message. Its ID holds all of that, so buttons outlive a restart. Arguments
// may include ones the command does not offer as options, such as a page.
type button struct {
	label string
	id    string
	off   bool
}

const maxButtonID = 100 // Discord's limit

// again is a button for the running command, with some arguments changed. Args
// come in pairs of name and value; an empty value removes the argument.
func (c *call) again(command, label string, off bool, args ...string) button {
	v := url.Values{}
	for name, val := range c.args {
		v.Set(name, val)
	}
	for i := 0; i < len(args); i += 2 {
		v.Set(args[i], args[i+1])
	}
	for name := range v {
		if v.Get(name) == "" {
			v.Del(name)
		}
	}
	return button{label, command + ":" + c.userID + ":" + v.Encode(), off}
}

func parseButton(id string) (command, userID string, args map[string]string, ok bool) {
	p := strings.SplitN(id, ":", 3)
	if len(p) != 3 {
		return "", "", nil, false
	}
	v, err := url.ParseQuery(p[2])
	if err != nil {
		return "", "", nil, false
	}
	args = map[string]string{}
	for name := range v {
		args[name] = v.Get(name)
	}
	return p[0], p[1], args, true
}

func (r *reply) components() []discordgo.MessageComponent {
	var out []discordgo.MessageComponent
	for _, row := range r.buttons {
		var ar discordgo.ActionsRow
		for _, x := range row {
			ar.Components = append(ar.Components, discordgo.Button{Label: x.label, CustomID: x.id, Disabled: x.off, Style: discordgo.SecondaryButton})
		}
		out = append(out, ar)
	}
	return out
}

// handleClick lets anyone who can see a message turn its pages. The command runs
// as whoever sent it first, and checks again that both people are still here.
func (b *Bot) handleClick(ctx context.Context, i *discordgo.InteractionCreate) {
	name, owner, args, ok := parseButton(i.MessageComponentData().CustomID)
	cmd := b.byName[name]
	if !ok || cmd == nil {
		return
	}
	clicker := i.User
	if i.Member != nil {
		clicker = i.Member.User
	}
	if cmd.click != nil {
		cmd.click(b, ctx, i, cmd, clicker.ID, args)
		return
	}
	if !b.allow(clicker.ID) {
		err := b.dg.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{Content: "One moment, you're going a little fast.", Flags: discordgo.MessageFlagsEphemeral},
		})
		if err != nil {
			slog.Error("answering click", "command", name, "err", err)
		}
		return
	}
	err := b.dg.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredMessageUpdate})
	if err != nil {
		slog.Error("acknowledging click", "command", name, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	r := b.run(cmd, &call{ctx: ctx, guildID: i.GuildID, channelID: i.ChannelID, userID: owner, args: args})
	if r.failed { // keep the message as it was
		_, err = b.dg.FollowupMessageCreate(i.Interaction, false, &discordgo.WebhookParams{
			Content: r.text, Flags: discordgo.MessageFlagsEphemeral, AllowedMentions: noMentions()})
	} else {
		var m *discordgo.Message
		if m, err = b.dg.InteractionResponseEdit(i.Interaction, r.edit()); err == nil && r.sent != nil {
			r.sent(m.ID)
		}
	}
	if err != nil {
		slog.Error("answering click", "command", name, "err", err)
	}
}
