// Package autopost copies new posts from a source chat to another Telegram chat.
package autopost

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const telegramAPIBase = "https://api.telegram.org"

var httpClient = &http.Client{Timeout: 15 * time.Second}

type telegramResponse struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
}

// SourceChatID returns the Bot API chat ID from configuredSourceChats that
// matches a raw MTProto chat ID. Values are intentionally kept as configured,
// because the Bot API needs the -100 prefix for channels and supergroups.
func SourceChatID(configuredSourceChats string, rawChatID int64) (string, bool) {
	for _, candidate := range strings.Split(configuredSourceChats, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		if normalizedChatID(candidate) == normalizedChatID(strconv.FormatInt(rawChatID, 10)) {
			return candidate, true
		}
	}
	return "", false
}

// ChannelChatID converts a raw MTProto channel ID to its Bot API form.
func ChannelChatID(rawChannelID int64) string {
	return "-100" + strconv.FormatInt(rawChannelID, 10)
}

// RawChatID converts a numeric Bot API chat ID to the ID used by MTProto.
func RawChatID(chatID string) (int64, error) {
	value := normalizedChatID(chatID)
	if value == "" {
		return 0, fmt.Errorf("chat ID is empty")
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("invalid numeric chat ID %q", chatID)
	}
	return parsed, nil
}

func normalizedChatID(chatID string) string {
	chatID = strings.TrimSpace(chatID)
	chatID = strings.TrimPrefix(chatID, "-100")
	chatID = strings.TrimPrefix(chatID, "-")
	return chatID
}

// CopyMedia sends an independent copy of a post, retaining its text, media and
// caption. A target chat is deliberately required: no configuration means no
// automatic publishing.
func CopyMedia(botToken, targetChat, sourceChat string, messageID int, silent bool) error {
	if strings.TrimSpace(targetChat) == "" {
		return nil
	}
	if strings.TrimSpace(botToken) == "" {
		return fmt.Errorf("BOT_TOKEN is required for automatic publishing")
	}
	if normalizedChatID(targetChat) == normalizedChatID(sourceChat) {
		return fmt.Errorf("automatic publishing source and target cannot be the same chat")
	}

	form := url.Values{
		"chat_id":      {targetChat},
		"from_chat_id": {sourceChat},
		"message_id":   {strconv.Itoa(messageID)},
	}
	if silent {
		form.Set("disable_notification", "true")
	}

	response, err := httpClient.PostForm(telegramAPIBase+"/bot"+botToken+"/copyMessage", form)
	if err != nil {
		return fmt.Errorf("calling Telegram copyMessage: %w", err)
	}
	defer response.Body.Close()

	var result telegramResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return fmt.Errorf("reading Telegram copyMessage response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices || !result.OK {
		if result.Description == "" {
			result.Description = response.Status
		}
		return fmt.Errorf("Telegram copyMessage failed: %s", result.Description)
	}
	return nil
}

// SendText posts a short operational message to a configured review chat.
// It deliberately uses the Bot API so it also works when the user session is
// monitoring a source group the bot itself cannot join.
func SendText(botToken, targetChat, text string, silent bool) error {
	if strings.TrimSpace(targetChat) == "" {
		return nil
	}
	if strings.TrimSpace(botToken) == "" {
		return fmt.Errorf("BOT_TOKEN is required for automatic review messages")
	}
	form := url.Values{
		"chat_id": {targetChat},
		"text":    {text},
	}
	if silent {
		form.Set("disable_notification", "true")
	}
	response, err := httpClient.PostForm(telegramAPIBase+"/bot"+botToken+"/sendMessage", form)
	if err != nil {
		return fmt.Errorf("calling Telegram sendMessage: %w", err)
	}
	defer response.Body.Close()
	var result telegramResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return fmt.Errorf("reading Telegram sendMessage response: %w", err)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices || !result.OK {
		if result.Description == "" {
			result.Description = response.Status
		}
		return fmt.Errorf("Telegram sendMessage failed: %s", result.Description)
	}
	return nil
}
