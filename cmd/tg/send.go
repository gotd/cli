package main

import (
	"context"
	"fmt"
	"io"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"

	"github.com/gotd/td/telegram/message/unpack"
	"github.com/gotd/td/tg"
)

// sentResult is the result of a command that sends a message.
type sentResult struct {
	Peer      string `json:"peer,omitempty"`
	MessageID int    `json:"message_id"`
}

// MarshalText renders a short acknowledgement.
func (r sentResult) MarshalText(w io.Writer) error {
	_, err := fmt.Fprintf(w, "sent message #%d\n", r.MessageID)
	return err
}

func (a *app) newSendCmd() *cobra.Command {
	var (
		peer string
		msg  messageOptions
	)

	cmd := &cobra.Command{
		Use:     "send [flags] [text]",
		Short:   "Send a message to a peer",
		GroupID: groupMessaging,
		Long: `Send a text message. With no --peer, the message goes to your own
Saved Messages, which is handy for notes and agent self-messaging.

A peer with no username or phone can be addressed by its numeric id with the
"id:" prefix (the "id" field in ` + "`tg chats list --output json`" + `), provided
it has been cached first by running ` + "`tg chats list`" + `.
If the ID matches more than one peer, specify the type shown in the list
with id:user:42, id:chat:42 or id:channel:42.`,
		Example: `  # Message yourself (Saved Messages)
  tg send "hello"

  # Message a channel or user
  tg send --peer @durov "hi there"

  # Message a peer without a username, by numeric id (cache it first)
  tg chats list >/dev/null && tg send --peer id:2201861038 "hi"

  # HTML formatting, sent silently
  tg send --peer @durov --html --silent "<b>bold</b>"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var text string
			if len(args) > 0 {
				text = args[0]
			}

			return a.run(cmd.Context(), runParams{auth: authUser}, func(ctx context.Context, api *tg.Client) error {
				sender, m, err := a.sender(api)
				if err != nil {
					return err
				}
				bf, err := builderFor(ctx, m, sender, peer)
				if err != nil {
					return err
				}

				b, options := msg.apply(bf, text)
				id, err := unpack.MessageID(b.StyledText(ctx, options...))
				if err != nil {
					return errors.Wrap(err, "send")
				}
				return a.printer.Emit(sentResult{Peer: peer, MessageID: id})
			})
		},
	}

	fs := cmd.Flags()
	fs.StringVarP(&peer, "peer", "p", "",
		"peer to write (username, phone, deep link, id:<n> or id:<kind>:<n>); default: yourself")
	msg.register(fs)
	registerPeerCompletion(cmd, "peer")

	return cmd
}
