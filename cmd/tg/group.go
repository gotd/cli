package main

import (
	"context"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
)

// resolvePeerArg resolves a single peer string (supporting the "id:" prefix) to
// a typed peers.Peer.
func resolvePeerArg(ctx context.Context, m *peerManager, arg string) (peers.Peer, error) {
	if isIDArg(arg) {
		return m.resolveID(ctx, arg)
	}
	return m.Resolve(ctx, arg)
}

// resolveUsers resolves peer strings to input users.
func resolveUsers(ctx context.Context, m *peerManager, args []string) ([]tg.InputUserClass, error) {
	users := make([]tg.InputUserClass, 0, len(args))
	for _, a := range args {
		p, err := resolvePeerArg(ctx, m, a)
		if err != nil {
			return nil, errors.Wrapf(err, "resolve %q", a)
		}
		u, ok := p.(peers.User)
		if !ok {
			return nil, errors.Errorf("%q is not a user", a)
		}
		users = append(users, u.InputUser())
	}
	return users, nil
}

// asInputChannel resolves a peer string to an input channel.
func asInputChannel(ctx context.Context, m *peerManager, arg string) (tg.InputChannelClass, error) {
	p, err := resolvePeerArg(ctx, m, arg)
	if err != nil {
		return nil, errors.Wrapf(err, "resolve %q", arg)
	}
	ch, ok := p.(peers.Channel)
	if !ok {
		return nil, errors.Errorf("%q is not a channel or supergroup", arg)
	}
	return ch.InputChannel(), nil
}

func (a *app) newCreateGroupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "create-group <title> [user]...",
		Short:   "Create a basic group, optionally with members",
		GroupID: groupChats,
		Args:    cobra.MinimumNArgs(1),
		Example: `  tg create-group "Project" @alice @bob
  tg create-group "Just me"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				m, err := a.manager(api)
				if err != nil {
					return err
				}
				users, err := resolveUsers(ctx, m, args[1:])
				if err != nil {
					return err
				}
				res, err := api.MessagesCreateChat(ctx, &tg.MessagesCreateChatRequest{Title: args[0], Users: users})
				if err != nil {
					return errors.Wrap(err, "messages.createChat")
				}
				if ref, ok := firstChatRef(res.Updates); ok {
					return a.printer.Emit(ref)
				}
				return a.printer.Emit(okResult{OK: true})
			})
		},
	}
	return cmd
}

func (a *app) newCreateChannelCmd() *cobra.Command {
	var (
		about     string
		broadcast bool
		forum     bool
	)

	cmd := &cobra.Command{
		Use:     "create-channel <title>",
		Short:   "Create a channel or supergroup",
		GroupID: groupChats,
		Args:    cobra.ExactArgs(1),
		Long:    "Create a supergroup by default, or a broadcast channel with --broadcast.",
		Example: `  tg create-channel "News" --broadcast --about "Updates"
  tg create-channel "Team"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				res, err := api.ChannelsCreateChannel(ctx, &tg.ChannelsCreateChannelRequest{
					Title:     args[0],
					About:     about,
					Broadcast: broadcast,
					Megagroup: !broadcast,
					Forum:     forum,
				})
				if err != nil {
					return errors.Wrap(err, "channels.createChannel")
				}
				if ref, ok := firstChatRef(res); ok {
					return a.printer.Emit(ref)
				}
				return a.printer.Emit(okResult{OK: true})
			})
		},
	}

	fs := cmd.Flags()
	fs.StringVar(&about, "about", "", "channel description")
	fs.BoolVar(&broadcast, "broadcast", false, "create a broadcast channel (default: supergroup)")
	fs.BoolVar(&forum, "forum", false, "enable forum topics (supergroups)")

	return cmd
}

func (a *app) newInviteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "invite <peer> <user>...",
		Short:   "Invite users to a group or channel",
		Example: "  tg invite id:123456 @example_user",
		Long: "Invite users to a group or channel. For a private group without a username, " +
			"run 'tg chats list --output json' and use its cached raw peer ID as id:<n>.",
		GroupID:           groupChats,
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: peerArgCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				m, err := a.manager(api)
				if err != nil {
					return err
				}
				if err := runInvite(ctx, api, m, args[0], args[1:]); err != nil {
					return err
				}
				return a.printer.Emit(okResult{OK: true})
			})
		},
	}
	return cmd
}

func runInvite(ctx context.Context, api *tg.Client, m *peerManager, target string, userArgs []string) error {
	users, err := resolveUsers(ctx, m, userArgs)
	if err != nil {
		return err
	}
	var peerObj peers.Peer
	if isIDArg(target) {
		peerObj, err = m.resolveCachedID(ctx, target, true)
	} else {
		peerObj, err = m.Resolve(ctx, target)
	}
	if err != nil {
		return errors.Wrapf(err, "resolve %q", target)
	}

	missing := 0
	switch v := peerObj.(type) {
	case peers.Channel:
		res, err := api.ChannelsInviteToChannel(ctx, &tg.ChannelsInviteToChannelRequest{
			Channel: v.InputChannel(),
			Users:   users,
		})
		if err != nil {
			return errors.Wrap(err, "channels.inviteToChannel")
		}
		missing = len(res.MissingInvitees)
	case peers.Chat:
		for _, u := range users {
			res, err := api.MessagesAddChatUser(ctx, &tg.MessagesAddChatUserRequest{
				ChatID: v.ID(),
				UserID: u,
			})
			if err != nil {
				return errors.Wrap(err, "messages.addChatUser")
			}
			missing += len(res.MissingInvitees)
		}
	default:
		return errors.New("peer is not a group or channel")
	}
	if missing != 0 {
		return errors.Errorf("invite: Telegram did not invite %d user(s) out of %d", missing, len(users))
	}
	return nil
}

func (a *app) newLeaveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "leave <peer>",
		Short:             "Leave a group or channel",
		GroupID:           groupChats,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: peerArgCompletion,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				m, err := a.manager(api)
				if err != nil {
					return err
				}
				peerObj, err := m.Resolve(ctx, args[0])
				if err != nil {
					return errors.Wrapf(err, "resolve %q", args[0])
				}
				switch v := peerObj.(type) {
				case peers.Channel:
					_, err = api.ChannelsLeaveChannel(ctx, v.InputChannel())
				case peers.Chat:
					_, err = api.MessagesDeleteChatUser(ctx, &tg.MessagesDeleteChatUserRequest{
						ChatID: v.ID(),
						UserID: &tg.InputUserSelf{},
					})
				default:
					return errors.New("peer is not a group or channel")
				}
				if err != nil {
					return errors.Wrap(err, "leave")
				}
				return a.printer.Emit(okResult{OK: true})
			})
		},
	}
	return cmd
}
