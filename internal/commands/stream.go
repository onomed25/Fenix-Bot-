package commands

import (
	"fmt"
	"strings"

	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/utils"

	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/storage"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/telegram/message/styling"
	"github.com/gotd/td/tg"
)

func (m *command) LoadStream(dispatcher dispatcher.Dispatcher) {
	log := m.log.Named("start")
	defer log.Sugar().Info("Loaded")
	dispatcher.AddHandler(
		handlers.NewMessage(nil, sendLink),
	)
}

func supportedMediaFilter(m *types.Message) (bool, error) {
	if not := m.Media == nil; not {
		return false, dispatcher.EndGroups
	}
	switch m.Media.(type) {
	case *tg.MessageMediaDocument:
		return true, nil
	case *tg.MessageMediaPhoto:
		return true, nil
	case tg.MessageMediaClass:
		return false, dispatcher.EndGroups
	default:
		return false, nil
	}
}

func sendLink(ctx *ext.Context, u *ext.Update) error {
	chatId := u.EffectiveChat().GetID()
	peerChatId := ctx.PeerStorage.GetPeerById(chatId)

	isChannel := peerChatId.Type == int(storage.TypeChannel) || chatId == config.ValueOf.LogChannelID
	isUser := peerChatId.Type == int(storage.TypeUser)

	if !isUser && !isChannel {
		return dispatcher.EndGroups
	}

	if isUser {
		handled, err := HandleLoteMessage(ctx, u)
		if err != nil {
			utils.Logger.Sugar().Error(err)
			ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
			return dispatcher.EndGroups
		}
		if handled {
			return dispatcher.EndGroups
		}

		if len(config.ValueOf.AllowedUsers) != 0 && !utils.Contains(config.ValueOf.AllowedUsers, chatId) {
			ctx.Reply(u, ext.ReplyTextString("You are not allowed to use this bot."), nil)
			return dispatcher.EndGroups
		}
	} else if isChannel {
		// Se for canal, processa se for o canal de log configurado (ou se LogChannelID não estiver restrito)
		if config.ValueOf.LogChannelID != 0 && chatId != config.ValueOf.LogChannelID {
			return dispatcher.EndGroups
		}
	}

	if config.ValueOf.DisableLink {
		return dispatcher.EndGroups
	}

	supported, err := supportedMediaFilter(u.EffectiveMessage)
	if err != nil {
		return err
	}
	if !supported {
		if isUser {
			ctx.Reply(u, ext.ReplyTextString("Sorry, this message type is unsupported."), nil)
		}
		return dispatcher.EndGroups
	}

	var messageID int
	var doc tg.MessageMediaClass

	if isChannel && (config.ValueOf.LogChannelID == 0 || chatId == config.ValueOf.LogChannelID) {
		// Mensagem já está dentro do canal de backup: usa o ID e Media diretos sem precisar encaminhar
		messageID = u.EffectiveMessage.ID
		doc = u.EffectiveMessage.Media
	} else {
		update, err := utils.ForwardMessages(ctx, chatId, config.ValueOf.LogChannelID, u.EffectiveMessage.ID)
		if err != nil {
			utils.Logger.Sugar().Error(err)
			if isUser {
				ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
			}
			return dispatcher.EndGroups
		}
		if len(update.Updates) < 2 {
			if isUser {
				ctx.Reply(u, ext.ReplyTextString("Error - unexpected update structure from Telegram"), nil)
			}
			return dispatcher.EndGroups
		}
		msgIDUpdate, ok := update.Updates[0].(*tg.UpdateMessageID)
		if !ok {
			if isUser {
				ctx.Reply(u, ext.ReplyTextString("Error - unexpected update type"), nil)
			}
			return dispatcher.EndGroups
		}
		messageID = msgIDUpdate.ID
		newMsg, ok := update.Updates[1].(*tg.UpdateNewChannelMessage)
		if !ok {
			if isUser {
				ctx.Reply(u, ext.ReplyTextString("Error - unexpected channel message update"), nil)
			}
			return dispatcher.EndGroups
		}
		msg, ok := newMsg.Message.(*tg.Message)
		if !ok {
			if isUser {
				ctx.Reply(u, ext.ReplyTextString("Error - unexpected message type"), nil)
			}
			return dispatcher.EndGroups
		}
		doc = msg.Media
	}

	file, err := utils.FileFromMedia(doc)
	if err != nil {
		if isUser {
			ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
		}
		return dispatcher.EndGroups
	}
	fullHash := utils.PackFile(
		file.FileName,
		file.FileSize,
		file.MimeType,
		file.ID,
	)
	hash := utils.GetShortHash(fullHash)
	link := fmt.Sprintf("%s/stream/%d?hash=%s", config.ValueOf.Host, messageID, hash)
	text := styling.Code(link)
	row := tg.KeyboardButtonRow{
		Buttons: []tg.KeyboardButtonClass{
			&tg.KeyboardButtonURL{
				Text: "Download",
				URL:  link + "&d=true",
			},
		},
	}
	if strings.Contains(file.MimeType, "video") || strings.Contains(file.MimeType, "audio") || strings.Contains(file.MimeType, "pdf") {
		row.Buttons = append(row.Buttons, &tg.KeyboardButtonURL{
			Text: "Stream",
			URL:  link,
		})
	}
	markup := &tg.ReplyInlineMarkup{
		Rows: []tg.KeyboardButtonRow{row},
	}
	if strings.Contains(link, "http://localhost") {
		_, err = ctx.Reply(u, ext.ReplyTextStyledText(text), &ext.ReplyOpts{
			NoWebpage:        false,
			ReplyToMessageId: u.EffectiveMessage.ID,
		})
	} else {
		_, err = ctx.Reply(u, ext.ReplyTextStyledText(text), &ext.ReplyOpts{
			Markup:           markup,
			NoWebpage:        false,
			ReplyToMessageId: u.EffectiveMessage.ID,
		})
	}
	if err != nil {
		utils.Logger.Sugar().Error(err)
		ctx.Reply(u, ext.ReplyTextString(fmt.Sprintf("Error - %s", err.Error())), nil)
	}
	return dispatcher.EndGroups
}
