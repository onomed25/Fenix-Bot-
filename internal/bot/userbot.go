package bot

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/autopost"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/celestix/gotgproto/dispatcher"
	"github.com/celestix/gotgproto/dispatcher/handlers"
	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/sessionMaker"
	"github.com/celestix/gotgproto/storage"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

type UserBotStruct struct {
	log    *zap.Logger
	client *gotgproto.Client
}

const backfillStateFile = "userbot_backfill_state.json"

type backfillState struct {
	Offsets map[string]int `json:"offsets"`
}

var UserBot *UserBotStruct = &UserBotStruct{}

func StartUserBot(l *zap.Logger) {
	log := l.Named("USERBOT")
	if config.ValueOf.UserSession == "" {
		log.Warn("User session is empty")
		return
	}
	log.Sugar().Infoln("Starting userbot")
	client, err := gotgproto.NewClient(
		int(config.ValueOf.ApiID),
		config.ValueOf.ApiHash,
		gotgproto.ClientTypePhone(""),
		&gotgproto.ClientOpts{
			Session:           sessionMaker.PyrogramSession(config.ValueOf.UserSession),
			InMemory:          true,
			DisableCopyright:  true,
			Resolver:          NewDCResolver(),
			CompressThreshold: -1,
		},
	)
	if err != nil {
		log.Error("Failed to start userbot", zap.Error(err))
		return
	}
	UserBot.log = log
	UserBot.client = client
	log.Info("Userbot started", zap.String("username", client.Self.Username), zap.String("FirstName", client.Self.FirstName), zap.String("LastName", client.Self.LastName))
	UserBot.client.Dispatcher.AddHandler(handlers.NewMessage(nil, UserBot.reportOwnChatID))
	if !config.ValueOf.UserbotOnly {
		if err := UserBot.AddBotsAsAdmins(); err != nil {
			log.Warn("Failed to add bots as admins; continuing with the userbot monitor", zap.Error(err))
		}
	}
	UserBot.startSourceMonitor()
	UserBot.startBackfill()
}

// reportOwnChatID lets the signed-in user discover IDs even in groups where
// the regular bot was never added. Send /chatid from that account in a group.
func (u *UserBotStruct) reportOwnChatID(ctx *ext.Context, update *ext.Update) error {
	if update.EffectiveMessage == nil || !update.EffectiveMessage.Out || !strings.EqualFold(strings.TrimSpace(update.EffectiveMessage.Text), "/chatid") {
		return nil
	}
	chatID := update.EffectiveChat().GetID()
	peer := ctx.PeerStorage.GetPeerById(chatID)
	botAPIChatID := fmt.Sprintf("-%d", chatID)
	if peer.Type == int(storage.TypeChannel) {
		botAPIChatID = autopost.ChannelChatID(chatID)
	}
	if _, err := ctx.Reply(update, ext.ReplyTextString("ID deste chat para a configuração:\n`"+botAPIChatID+"`"), nil); err != nil {
		u.log.Warn("Could not reply with the chat ID", zap.Error(err))
	}
	return dispatcher.EndGroups
}

func (u *UserBotStruct) startSourceMonitor() {
	if config.ValueOf.UserbotSourceChats == "" {
		return
	}
	if u.targetChat() == "" {
		u.log.Warn("USERBOT_SOURCE_CHATS is set but neither USERBOT_TARGET_CHAT nor AUTO_POST_TARGET_CHAT is set")
		return
	}
	if err := u.cacheDialogs(); err != nil {
		u.log.Warn("Could not preload Telegram dialogs; send one message in the destination group after startup", zap.Error(err))
	}
	u.client.Dispatcher.AddHandler(handlers.NewMessage(nil, u.forwardMonitoredPost))
	u.log.Info("Userbot source monitor enabled")
}

// cacheDialogs stores recent chats so the user session can resolve the private
// destination group's access hash before the first forwarded post arrives.
func (u *UserBotStruct) cacheDialogs() error {
	ctx := u.client.CreateContext()
	dialogs, err := u.client.API().MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
		OffsetPeer: &tg.InputPeerEmpty{},
		Limit:      100,
	})
	if err != nil {
		return err
	}
	var chats []tg.ChatClass
	switch result := dialogs.(type) {
	case *tg.MessagesDialogs:
		chats = result.Chats
	case *tg.MessagesDialogsSlice:
		chats = result.Chats
	}
	for _, chat := range chats {
		switch peer := chat.(type) {
		case *tg.Channel:
			u.client.PeerStorage.AddPeer(peer.ID, peer.AccessHash, storage.TypeChannel, peer.Username)
		case *tg.Chat:
			u.client.PeerStorage.AddPeer(peer.ID, 0, storage.TypeChat, "")
		}
	}
	return nil
}

func (u *UserBotStruct) forwardMonitoredPost(ctx *ext.Context, update *ext.Update) error {
	if update.EffectiveMessage == nil {
		return dispatcher.EndGroups
	}
	sourceChatID := update.EffectiveChat().GetID()
	if _, monitored := autopost.SourceChatID(config.ValueOf.UserbotSourceChats, sourceChatID); !monitored {
		return dispatcher.EndGroups
	}
	if !sourceTopicAllowed(update.EffectiveMessage) {
		return dispatcher.EndGroups
	}
	targetChatID, err := autopost.RawChatID(u.targetChat())
	if err != nil {
		u.log.Error("Invalid AUTO_POST_TARGET_CHAT for userbot", zap.Error(err))
		return dispatcher.EndGroups
	}
	if sourceChatID == targetChatID {
		u.log.Error("Userbot source and target cannot be the same chat")
		return dispatcher.EndGroups
	}

	fromPeer := ctx.PeerStorage.GetInputPeerById(sourceChatID)
	toPeer := ctx.PeerStorage.GetInputPeerById(targetChatID)
	if fromPeer.Zero() || toPeer.Zero() {
		u.log.Warn("Could not resolve a source or destination chat; send a message in the destination group to refresh its session", zap.Int64("sourceChatID", sourceChatID), zap.Int64("targetChatID", targetChatID))
		return dispatcher.EndGroups
	}
	err = u.forwardMessage(ctx, fromPeer, toPeer, update.EffectiveMessage.ID)
	if err != nil {
		return fmt.Errorf("forwarding message %d from monitored chat: %w", update.EffectiveMessage.ID, err)
	}
	u.log.Debug("Forwarded post from monitored chat", zap.Int64("sourceChatID", sourceChatID), zap.Int("messageID", update.EffectiveMessage.ID))
	return dispatcher.EndGroups
}

// sourceTopicAllowed limits a forum source to selected topic roots. Telegram
// puts the root message in ReplyToTopID for messages posted inside a topic.
func sourceTopicAllowed(message *types.Message) bool {
	configured := strings.TrimSpace(config.ValueOf.UserbotSourceTopicIDs)
	if configured == "" {
		return true
	}
	reply, ok := message.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || !reply.GetForumTopic() {
		return false
	}
	topicID, ok := reply.GetReplyToTopID()
	if !ok || topicID <= 0 {
		topicID, ok = reply.GetReplyToMsgID()
	}
	if !ok || topicID <= 0 {
		return false
	}
	for _, configuredID := range strings.Split(configured, ",") {
		configuredID = strings.TrimSpace(configuredID)
		if configuredID == "" {
			continue
		}
		id, err := strconv.Atoi(configuredID)
		if err == nil && id == topicID {
			return true
		}
	}
	return false
}

// targetChat keeps the original AUTO_POST_TARGET_CHAT behaviour, but lets the
// user session send source files to the private LOG_CHANNEL for auto-ingest.
func (u *UserBotStruct) targetChat() string {
	if strings.TrimSpace(config.ValueOf.UserbotTargetChat) != "" {
		return config.ValueOf.UserbotTargetChat
	}
	return config.ValueOf.AutoPostTargetChat
}

func (u *UserBotStruct) forwardMessage(ctx *ext.Context, fromPeer, toPeer tg.InputPeerClass, messageID int) error {
	_, err := ctx.Raw.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
		Silent:   config.ValueOf.AutoPostSilent,
		FromPeer: fromPeer,
		ID:       []int{messageID},
		RandomID: []int64{rand.Int63()},
		ToPeer:   toPeer,
	})
	return err
}

func (u *UserBotStruct) startBackfill() {
	if config.ValueOf.UserbotBackfillLimit <= 0 {
		return
	}
	go func() {
		if err := u.backfillOlderPosts(); err != nil {
			u.log.Error("Could not import older posts", zap.Error(err))
		}
	}()
}

// backfillOlderPosts imports a small page of messages from one forum topic.
// It records a cursor after each successful forward, so restarting the app
// continues with older messages instead of importing the same page again.
func (u *UserBotStruct) backfillOlderPosts() error {
	if config.ValueOf.UserbotBackfillSourceChat == "" || config.ValueOf.UserbotBackfillTopicID <= 0 || u.targetChat() == "" {
		return fmt.Errorf("USERBOT_BACKFILL_SOURCE_CHAT, USERBOT_BACKFILL_TOPIC_ID and USERBOT_TARGET_CHAT (or AUTO_POST_TARGET_CHAT) are required for importing older posts")
	}
	limit := config.ValueOf.UserbotBackfillLimit
	if limit > 50 {
		limit = 50
	}
	sourceID, err := autopost.RawChatID(config.ValueOf.UserbotBackfillSourceChat)
	if err != nil {
		return err
	}
	targetID, err := autopost.RawChatID(u.targetChat())
	if err != nil {
		return err
	}
	if sourceID == targetID {
		return fmt.Errorf("import source and destination cannot be the same chat")
	}

	ctx := u.client.CreateContext()
	fromPeer := ctx.PeerStorage.GetInputPeerById(sourceID)
	toPeer := ctx.PeerStorage.GetInputPeerById(targetID)
	if fromPeer.Zero() || toPeer.Zero() {
		return fmt.Errorf("could not resolve source or destination chat; send a message in the destination group and restart")
	}

	key := fmt.Sprintf("%d:%d", sourceID, config.ValueOf.UserbotBackfillTopicID)
	state, err := loadBackfillState()
	if err != nil {
		return err
	}
	offsetID := state.Offsets[key]
	posts, err := ctx.Raw.MessagesGetReplies(ctx, &tg.MessagesGetRepliesRequest{
		Peer:     fromPeer,
		MsgID:    config.ValueOf.UserbotBackfillTopicID,
		OffsetID: offsetID,
		Limit:    limit,
	})
	if err != nil {
		return err
	}

	var messages []tg.MessageClass
	switch result := posts.(type) {
	case *tg.MessagesMessages:
		messages = result.Messages
	case *tg.MessagesMessagesSlice:
		messages = result.Messages
	case *tg.MessagesChannelMessages:
		messages = result.Messages
	}

	forwarded := 0
	lowestID := 0
	for _, item := range messages {
		message, ok := item.(*tg.Message)
		if !ok {
			continue
		}
		if err := u.forwardMessage(ctx, fromPeer, toPeer, message.ID); err != nil {
			return fmt.Errorf("forwarding older message %d: %w", message.ID, err)
		}
		if lowestID == 0 || message.ID < lowestID {
			lowestID = message.ID
		}
		state.Offsets[key] = message.ID
		if err := saveBackfillState(state); err != nil {
			return err
		}
		forwarded++
		time.Sleep(750 * time.Millisecond)
	}
	if lowestID == 0 {
		u.log.Info("No older posts found to import", zap.Int("topicID", config.ValueOf.UserbotBackfillTopicID))
		return nil
	}
	u.log.Info("Imported older posts", zap.Int("count", forwarded), zap.Int("topicID", config.ValueOf.UserbotBackfillTopicID), zap.Int("nextOffsetID", state.Offsets[key]))
	return nil
}

func loadBackfillState() (backfillState, error) {
	state := backfillState{Offsets: make(map[string]int)}
	data, err := os.ReadFile(backfillStateFile)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("reading backfill state: %w", err)
	}
	if state.Offsets == nil {
		state.Offsets = make(map[string]int)
	}
	return state, nil
}

func saveBackfillState(state backfillState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(backfillStateFile, data, 0600)
}

func (u *UserBotStruct) AddBotsAsAdmins() error {
	u.log.Info("Preparing to add bots as admins")
	ctx := u.client.CreateContext()
	channel := config.ValueOf.LogChannelID
	channelInfos, err := u.client.API().ChannelsGetChannels(
		ctx,
		[]tg.InputChannelClass{
			&tg.InputChannel{
				ChannelID: channel,
			},
		},
	)
	if err != nil {
		u.log.Error("Failed to get channel info", zap.Error(err))
		return errors.New("failed to get channel info")
	}
	if len(channelInfos.GetChats()) == 0 {
		return errors.New("no channels found")
	}
	inputChannel := channelInfos.GetChats()[0].(*tg.Channel).AsInput()
	currentAdmins := []int64{}
	admins, err := u.client.API().ChannelsGetParticipants(ctx, &tg.ChannelsGetParticipantsRequest{
		Channel: inputChannel,
		Filter:  &tg.ChannelParticipantsAdmins{},
		Offset:  0,
		Limit:   100,
	})
	if err != nil {
		u.log.Error("Failed to get admins", zap.Error(err))
		return err
	}
	for _, admin := range admins.(*tg.ChannelsChannelParticipants).Participants {
		if user, ok := admin.(*tg.ChannelParticipantAdmin); ok {
			currentAdmins = append(currentAdmins, user.UserID)
		}
	}
	for _, bot := range Workers.Bots {
		isAdmin := false
		for _, admin := range currentAdmins {
			if admin == bot.Self.ID {
				u.log.Sugar().Infof("Bot @%s is already an admin", bot.Self.Username)
				isAdmin = true
				continue
			}
		}
		if isAdmin {
			continue
		}
		botInfo, err := ctx.ResolveUsername(bot.Self.Username)
		if err != nil {
			u.log.Warn(err.Error())
		}
		_, err = u.client.API().ChannelsEditAdmin(
			u.client.CreateContext().Context,
			&tg.ChannelsEditAdminRequest{
				Channel: inputChannel,
				UserID:  botInfo.GetInputUser(),
				AdminRights: tg.ChatAdminRights{
					PostMessages: true,
				},
				Rank: "admin",
			},
		)
		if err != nil {
			u.log.Sugar().Warnf("Failed to add @%s as admin", bot.Self.Username)
			u.log.Warn(err.Error())
		}
		u.log.Sugar().Infof("Added @%s as admin", bot.Self.Username)
	}
	return nil
}
