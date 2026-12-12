package commands

import (
	"fmt"

	"EverythingSuckz/fsb/internal/autopost"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/storage"
)

// LoadChatID exposes a safe way to obtain the exact Bot API chat ID needed by
// AUTO_POST_TARGET_CHAT and AUTO_POST_SOURCE_CHATS.
func (m *command) LoadChatID(dispatcher dispatcher.Dispatcher) {
	dispatcher.AddHandler(handlers.NewCommand("chatid", showChatID))
}

func showChatID(ctx *ext.Context, u *ext.Update) error {
	chatID := u.EffectiveChat().GetID()
	peer := ctx.PeerStorage.GetPeerById(chatID)
	botAPIChatID := fmt.Sprintf("-%d", chatID)
	if peer.Type == int(storage.TypeChannel) {
		botAPIChatID = autopost.ChannelChatID(chatID)
	}
	_, err := ctx.Reply(u, ext.ReplyTextString("ID deste chat para a configuração:\n`"+botAPIChatID+"`"), nil)
	return err
}
