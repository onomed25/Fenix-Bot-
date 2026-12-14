package config

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var ValueOf = &config{}

type allowedUsers []int64

func (au *allowedUsers) Decode(value string) error {
	if value == "" {
		return nil
	}
	ids := strings.Split(string(value), ",")
	for _, id := range ids {
		idInt, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return err
		}
		*au = append(*au, idInt)
	}
	return nil
}

type config struct {
	ApiID             int32        `envconfig:"API_ID" required:"true"`
	ApiHash           string       `envconfig:"API_HASH" required:"true"`
	BotToken          string       `envconfig:"BOT_TOKEN"`
	LogChannelID      int64        `envconfig:"LOG_CHANNEL"`
	Dev               bool         `envconfig:"DEV" default:"false"`
	Port              int          `envconfig:"PORT" default:"8080"`
	Host              string       `envconfig:"HOST" default:""`
	HashLength        int          `envconfig:"HASH_LENGTH" default:"6"`
	UseSessionFile    bool         `envconfig:"USE_SESSION_FILE" default:"true"`
	UserSession       string       `envconfig:"USER_SESSION"`
	UsePublicIP       bool         `envconfig:"USE_PUBLIC_IP" default:"false"`
	AllowedUsers      allowedUsers `envconfig:"ALLOWED_USERS"`
	DisableLink       bool         `envconfig:"DISABLE_LINK" default:"false"`
	FenixFlixAPIURL   string       `envconfig:"FENIXFLIX_API_URL" default:""`
	FenixFlixPassword string       `envconfig:"FENIXFLIX_PASSWORD" default:""`
	// AutoPostTargetChat receives copies of new posts from configured sources.
	// Leave it empty to keep automatic publishing disabled.
	AutoPostTargetChat string `envconfig:"AUTO_POST_TARGET_CHAT" default:""`
	// AutoPostSourceChats is an optional comma-separated list of extra Telegram
	// group/channel IDs to monitor, in addition to LOG_CHANNEL.
	AutoPostSourceChats string `envconfig:"AUTO_POST_SOURCE_CHATS" default:""`
	// UserbotSourceChats is monitored by the logged-in USER_SESSION. This lets
	// the account copy posts from groups where a normal bot is not an admin.
	UserbotSourceChats string `envconfig:"USERBOT_SOURCE_CHATS" default:""`
	// UserbotSourceTopicIDs optionally restricts USERBOT_SOURCE_CHATS to forum
	// topic root message IDs, for example 5121. Leave empty for all topics.
	UserbotSourceTopicIDs string `envconfig:"USERBOT_SOURCE_TOPIC_IDS" default:""`
	// UserbotTargetChat overrides AUTO_POST_TARGET_CHAT for copies made by the
	// account session. Point this at LOG_CHANNEL when automatic FenixFlix ingest
	// is enabled, so the regular bot can create a stream link for each file.
	UserbotTargetChat string `envconfig:"USERBOT_TARGET_CHAT" default:""`
	// Backfill imports older posts from one forum topic, newest first. A zero
	// limit disables it; the saved cursor prevents duplicates after restarts.
	UserbotBackfillSourceChat string `envconfig:"USERBOT_BACKFILL_SOURCE_CHAT" default:""`
	UserbotBackfillTopicID    int    `envconfig:"USERBOT_BACKFILL_TOPIC_ID" default:"0"`
	UserbotBackfillLimit      int    `envconfig:"USERBOT_BACKFILL_LIMIT" default:"0"`
	// UserbotOnly starts only the account-based monitor. It is useful when no
	// regular bot token or LOG_CHANNEL is available.
	UserbotOnly    bool `envconfig:"USERBOT_ONLY" default:"false"`
	AutoPostSilent bool `envconfig:"AUTO_POST_SILENT" default:"false"`
	// AutoIngest turns files received in LOG_CHANNEL into FenixFlix upload
	// candidates. Review is the safe default; publish sends only confident
	// matches directly to the configured FenixFlix upload endpoint.
	AutoIngestEnabled     bool   `envconfig:"AUTO_INGEST_ENABLED" default:"false"`
	AutoIngestMode        string `envconfig:"AUTO_INGEST_MODE" default:"review"`
	AutoIngestReviewChat  string `envconfig:"AUTO_INGEST_REVIEW_CHAT" default:""`
	AutoIngestColaborador string `envconfig:"AUTO_INGEST_COLABORADOR" default:""`
	StreamOnly            bool   `envconfig:"STREAM_ONLY" default:"false"`
	ForceIPv4             bool   `envconfig:"FORCE_IPV4" default:"true"`
	MultiTokens           []string

	// stream specific config
	StreamConcurrency int `envconfig:"STREAM_CONCURRENCY" default:"4"`
	StreamBufferCount int `envconfig:"STREAM_BUFFER_COUNT" default:"8"`
	StreamTimeoutSec  int `envconfig:"STREAM_TIMEOUT_SEC" default:"30"`
	StreamMaxRetries  int `envconfig:"STREAM_MAX_RETRIES" default:"3"`
}

var botTokenRegex = regexp.MustCompile(`MULTI\_TOKEN\d+=(.*)`)

func (c *config) loadFromEnvFile(log *zap.Logger) {
	envPath := filepath.Clean("fsb.env")
	log.Sugar().Infof("Trying to load ENV vars from %s", envPath)
	err := godotenv.Load(envPath)
	if err != nil {
		if os.IsNotExist(err) {
			log.Sugar().Errorf("ENV file not found: %s", envPath)
			log.Sugar().Info("Please create fsb.env file")
			log.Sugar().Info("For more info, refer: https://github.com/EverythingSuckz/TG-FileStreamBot/tree/golang#setting-up-things")
			log.Sugar().Info("Please ignore this message if you are hosting it in a service like Heroku or other alternatives.")
		} else {
			log.Fatal("Unknown error while parsing env file.", zap.Error(err))
		}
	}
}

func SetFlagsFromConfig(cmd *cobra.Command) {
	cmd.Flags().Int32("api-id", ValueOf.ApiID, "Telegram API ID")
	cmd.Flags().String("api-hash", ValueOf.ApiHash, "Telegram API Hash")
	cmd.Flags().String("bot-token", ValueOf.BotToken, "Telegram Bot Token")
	cmd.Flags().Int64("log-channel", ValueOf.LogChannelID, "Telegram Log Channel ID")
	cmd.Flags().Bool("dev", ValueOf.Dev, "Enable development mode")
	cmd.Flags().IntP("port", "p", ValueOf.Port, "Server port")
	cmd.Flags().String("host", ValueOf.Host, "Server host that will be included in links")
	cmd.Flags().Int("hash-length", ValueOf.HashLength, "Hash length in links")
	cmd.Flags().Bool("use-session-file", ValueOf.UseSessionFile, "Use session files")
	cmd.Flags().String("user-session", ValueOf.UserSession, "Pyrogram user session")
	cmd.Flags().Bool("use-public-ip", ValueOf.UsePublicIP, "Use public IP instead of local IP")
	cmd.Flags().Bool("disable-link", ValueOf.DisableLink, "Disable link generation and forwarding for files")
	cmd.Flags().Bool("stream-only", ValueOf.StreamOnly, "Run in stream-only mode (disable Telegram handlers)")
	cmd.Flags().Bool("force-ipv4", true, "Force IPv4 (tcp4) connections to Telegram DCs")
	cmd.Flags().String("fenixflix-api-url", ValueOf.FenixFlixAPIURL, "FenixFlix API upload URL")
	cmd.Flags().String("fenixflix-password", ValueOf.FenixFlixPassword, "FenixFlix upload password")
	cmd.Flags().String("auto-post-target-chat", ValueOf.AutoPostTargetChat, "Telegram group/channel ID for automatic content copies")
	cmd.Flags().String("auto-post-source-chats", ValueOf.AutoPostSourceChats, "Comma-separated Telegram group/channel IDs to monitor")
	cmd.Flags().String("userbot-source-chats", ValueOf.UserbotSourceChats, "Comma-separated chats monitored by USER_SESSION")
	cmd.Flags().String("userbot-source-topic-ids", ValueOf.UserbotSourceTopicIDs, "Comma-separated forum topic IDs monitored by USER_SESSION")
	cmd.Flags().String("userbot-target-chat", ValueOf.UserbotTargetChat, "Destination chat for copies made by USER_SESSION")
	cmd.Flags().String("userbot-backfill-source-chat", ValueOf.UserbotBackfillSourceChat, "Forum chat ID used to import older posts")
	cmd.Flags().Int("userbot-backfill-topic-id", ValueOf.UserbotBackfillTopicID, "Forum topic message ID used to import older posts")
	cmd.Flags().Int("userbot-backfill-limit", ValueOf.UserbotBackfillLimit, "Number of older posts to import per start")
	cmd.Flags().Bool("userbot-only", ValueOf.UserbotOnly, "Run only the account-based monitor")
	cmd.Flags().Bool("auto-post-silent", ValueOf.AutoPostSilent, "Send automatic content copies without notifications")
	cmd.Flags().Bool("auto-ingest-enabled", ValueOf.AutoIngestEnabled, "Create FenixFlix candidates from files in LOG_CHANNEL")
	cmd.Flags().String("auto-ingest-mode", ValueOf.AutoIngestMode, "FenixFlix ingest mode: review or publish")
	cmd.Flags().String("auto-ingest-review-chat", ValueOf.AutoIngestReviewChat, "Chat that receives FenixFlix ingest review messages")
	cmd.Flags().String("auto-ingest-colaborador", ValueOf.AutoIngestColaborador, "Collaborator name stored in automatic FenixFlix uploads")
	cmd.Flags().String("multi-token-txt-file", "", "Multi token txt file (Not implemented)")
	cmd.Flags().Int("stream-concurrency", ValueOf.StreamConcurrency, "Number of parallel block fetches")
	cmd.Flags().Int("stream-buffer-count", ValueOf.StreamBufferCount, "Number of blocks to prefetch")
	cmd.Flags().Int("stream-timeout-sec", ValueOf.StreamTimeoutSec, "Maximum time to wait for a single block (in seconds)")
	cmd.Flags().Int("stream-max-retries", ValueOf.StreamMaxRetries, "Number of retry attempts for failed fetches")
}

func (c *config) loadConfigFromArgs(log *zap.Logger, cmd *cobra.Command) {
	apiID, _ := cmd.Flags().GetInt32("api-id")
	if apiID != 0 {
		os.Setenv("API_ID", strconv.Itoa(int(apiID)))
	}
	apiHash, _ := cmd.Flags().GetString("api-hash")
	if apiHash != "" {
		os.Setenv("API_HASH", apiHash)
	}
	botToken, _ := cmd.Flags().GetString("bot-token")
	if botToken != "" {
		os.Setenv("BOT_TOKEN", botToken)
	}
	logChannelID, _ := cmd.Flags().GetString("log-channel")
	if logChannelID != "" {
		os.Setenv("LOG_CHANNEL", logChannelID)
	}
	dev, _ := cmd.Flags().GetBool("dev")
	if dev {
		os.Setenv("DEV", strconv.FormatBool(dev))
	}
	port, _ := cmd.Flags().GetInt("port")
	if port != 0 {
		os.Setenv("PORT", strconv.Itoa(port))
	}
	host, _ := cmd.Flags().GetString("host")
	if host != "" {
		os.Setenv("HOST", host)
	}
	hashLength, _ := cmd.Flags().GetInt("hash-length")
	if hashLength != 0 {
		os.Setenv("HASH_LENGTH", strconv.Itoa(hashLength))
	}
	useSessionFile, _ := cmd.Flags().GetBool("use-session-file")
	if useSessionFile {
		os.Setenv("USE_SESSION_FILE", strconv.FormatBool(useSessionFile))
	}
	userSession, _ := cmd.Flags().GetString("user-session")
	if userSession != "" {
		os.Setenv("USER_SESSION", userSession)
	}
	usePublicIP, _ := cmd.Flags().GetBool("use-public-ip")
	if usePublicIP {
		os.Setenv("USE_PUBLIC_IP", strconv.FormatBool(usePublicIP))
	}
	disableLink, _ := cmd.Flags().GetBool("disable-link")
	if disableLink {
		os.Setenv("DISABLE_LINK", strconv.FormatBool(disableLink))
	}
	streamOnly, _ := cmd.Flags().GetBool("stream-only")
	if streamOnly {
		os.Setenv("STREAM_ONLY", strconv.FormatBool(streamOnly))
	}
	if cmd.Flags().Changed("force-ipv4") {
		forceIPv4, _ := cmd.Flags().GetBool("force-ipv4")
		os.Setenv("FORCE_IPV4", strconv.FormatBool(forceIPv4))
	}
	fenixflixAPIURL, _ := cmd.Flags().GetString("fenixflix-api-url")
	if fenixflixAPIURL != "" {
		os.Setenv("FENIXFLIX_API_URL", fenixflixAPIURL)
	}
	fenixflixPassword, _ := cmd.Flags().GetString("fenixflix-password")
	if fenixflixPassword != "" {
		os.Setenv("FENIXFLIX_PASSWORD", fenixflixPassword)
	}
	autoPostTargetChat, _ := cmd.Flags().GetString("auto-post-target-chat")
	if autoPostTargetChat != "" {
		os.Setenv("AUTO_POST_TARGET_CHAT", autoPostTargetChat)
	}
	autoPostSourceChats, _ := cmd.Flags().GetString("auto-post-source-chats")
	if autoPostSourceChats != "" {
		os.Setenv("AUTO_POST_SOURCE_CHATS", autoPostSourceChats)
	}
	userbotSourceChats, _ := cmd.Flags().GetString("userbot-source-chats")
	if userbotSourceChats != "" {
		os.Setenv("USERBOT_SOURCE_CHATS", userbotSourceChats)
	}
	userbotSourceTopicIDs, _ := cmd.Flags().GetString("userbot-source-topic-ids")
	if userbotSourceTopicIDs != "" {
		os.Setenv("USERBOT_SOURCE_TOPIC_IDS", userbotSourceTopicIDs)
	}
	userbotTargetChat, _ := cmd.Flags().GetString("userbot-target-chat")
	if userbotTargetChat != "" {
		os.Setenv("USERBOT_TARGET_CHAT", userbotTargetChat)
	}
	userbotBackfillSourceChat, _ := cmd.Flags().GetString("userbot-backfill-source-chat")
	if userbotBackfillSourceChat != "" {
		os.Setenv("USERBOT_BACKFILL_SOURCE_CHAT", userbotBackfillSourceChat)
	}
	userbotBackfillTopicID, _ := cmd.Flags().GetInt("userbot-backfill-topic-id")
	if userbotBackfillTopicID > 0 {
		os.Setenv("USERBOT_BACKFILL_TOPIC_ID", strconv.Itoa(userbotBackfillTopicID))
	}
	userbotBackfillLimit, _ := cmd.Flags().GetInt("userbot-backfill-limit")
	if userbotBackfillLimit > 0 {
		os.Setenv("USERBOT_BACKFILL_LIMIT", strconv.Itoa(userbotBackfillLimit))
	}
	userbotOnly, _ := cmd.Flags().GetBool("userbot-only")
	if userbotOnly {
		os.Setenv("USERBOT_ONLY", strconv.FormatBool(userbotOnly))
	}
	autoPostSilent, _ := cmd.Flags().GetBool("auto-post-silent")
	if autoPostSilent {
		os.Setenv("AUTO_POST_SILENT", strconv.FormatBool(autoPostSilent))
	}
	autoIngestEnabled, _ := cmd.Flags().GetBool("auto-ingest-enabled")
	if autoIngestEnabled {
		os.Setenv("AUTO_INGEST_ENABLED", strconv.FormatBool(autoIngestEnabled))
	}
	autoIngestMode, _ := cmd.Flags().GetString("auto-ingest-mode")
	if autoIngestMode != "" {
		os.Setenv("AUTO_INGEST_MODE", autoIngestMode)
	}
	autoIngestReviewChat, _ := cmd.Flags().GetString("auto-ingest-review-chat")
	if autoIngestReviewChat != "" {
		os.Setenv("AUTO_INGEST_REVIEW_CHAT", autoIngestReviewChat)
	}
	autoIngestColaborador, _ := cmd.Flags().GetString("auto-ingest-colaborador")
	if autoIngestColaborador != "" {
		os.Setenv("AUTO_INGEST_COLABORADOR", autoIngestColaborador)
	}
	multiTokens, _ := cmd.Flags().GetString("multi-token-txt-file")
	if multiTokens != "" {
		os.Setenv("MULTI_TOKEN_TXT_FILE", multiTokens)
		// TODO: Add support for importing tokens from a separate file
	}
	streamConcurrency, _ := cmd.Flags().GetInt("stream-concurrency")
	if streamConcurrency != 0 {
		os.Setenv("STREAM_CONCURRENCY", strconv.Itoa(streamConcurrency))
	}
	streamBufferCount, _ := cmd.Flags().GetInt("stream-buffer-count")
	if streamBufferCount != 0 {
		os.Setenv("STREAM_BUFFER_COUNT", strconv.Itoa(streamBufferCount))
	}
	streamTimeoutSec, _ := cmd.Flags().GetInt("stream-timeout-sec")
	if streamTimeoutSec != 0 {
		os.Setenv("STREAM_TIMEOUT_SEC", strconv.Itoa(streamTimeoutSec))
	}
	streamMaxRetries, _ := cmd.Flags().GetInt("stream-max-retries")
	if streamMaxRetries != 0 {
		os.Setenv("STREAM_MAX_RETRIES", strconv.Itoa(streamMaxRetries))
	}
}

func (c *config) setupEnvVars(log *zap.Logger, cmd *cobra.Command) {
	c.loadFromEnvFile(log)
	c.loadConfigFromArgs(log, cmd)
	err := envconfig.Process("", c)
	if err != nil {
		log.Fatal("Error while parsing env variables", zap.Error(err))
	}
	var ipBlocked bool
	ip, err := getIP(c.UsePublicIP)
	if err != nil {
		log.Error("Error while getting IP", zap.Error(err))
		ipBlocked = true
	}
	if c.Host == "" {
		c.Host = "http://" + ip + ":" + strconv.Itoa(c.Port)
		if c.UsePublicIP {
			if ipBlocked {
				log.Sugar().Warn("Can't get public IP, using local IP")
			} else {
				log.Sugar().Warn("You are using a public IP, please be aware of the security risks while exposing your IP to the internet.")
				log.Sugar().Warn("Use 'HOST' variable to set a domain name")
			}
		}
		log.Sugar().Info("HOST not set, automatically set to " + c.Host)
	}
	val := reflect.ValueOf(c).Elem()
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "MULTI_TOKEN") {
			c.MultiTokens = append(c.MultiTokens, botTokenRegex.FindStringSubmatch(env)[1])
		}
	}
	val.FieldByName("MultiTokens").Set(reflect.ValueOf(c.MultiTokens))
}

func Load(log *zap.Logger, cmd *cobra.Command) {
	log = log.Named("Config")
	defer log.Info("Loaded config")
	ValueOf.setupEnvVars(log, cmd)
	ValueOf.LogChannelID = int64(stripInt(log, int(ValueOf.LogChannelID)))
	ValueOf.AutoIngestMode = strings.ToLower(strings.TrimSpace(ValueOf.AutoIngestMode))
	if ValueOf.AutoIngestMode != "review" && ValueOf.AutoIngestMode != "publish" {
		log.Sugar().Warnf("AUTO_INGEST_MODE must be review or publish; using review instead of %q", ValueOf.AutoIngestMode)
		ValueOf.AutoIngestMode = "review"
	}
	if ValueOf.HashLength == 0 {
		log.Sugar().Info("HASH_LENGTH can't be 0, defaulting to 6")
		ValueOf.HashLength = 6
	}
	if ValueOf.HashLength > 32 {
		log.Sugar().Info("HASH_LENGTH can't be more than 32, changing to 32")
		ValueOf.HashLength = 32
	}
	if ValueOf.HashLength < 5 {
		log.Sugar().Info("HASH_LENGTH can't be less than 5, defaulting to 6")
		ValueOf.HashLength = 6
	}
	if ValueOf.StreamConcurrency <= 0 {
		log.Sugar().Info("STREAM_CONCURRENCY must be greater than 0, defaulting to 4")
		ValueOf.StreamConcurrency = 4
	}
	if ValueOf.StreamBufferCount <= 0 {
		log.Sugar().Info("STREAM_BUFFER_COUNT must be greater than 0, defaulting to 8")
		ValueOf.StreamBufferCount = 8
	}
	if ValueOf.StreamTimeoutSec <= 0 {
		log.Sugar().Info("STREAM_TIMEOUT_SEC must be greater than 0, defaulting to 30 seconds")
		ValueOf.StreamTimeoutSec = 30
	}
	if ValueOf.StreamMaxRetries <= 0 {
		log.Sugar().Info("STREAM_MAX_RETRIES must be greater than 0, defaulting to 3")
		ValueOf.StreamMaxRetries = 3
	}
}

func getIP(public bool) (string, error) {
	var ip string
	var err error
	if public {
		ip, err = GetPublicIP()
	} else {
		ip, err = getInternalIP()
	}
	if ip == "" {
		ip = "localhost"
	}
	if err != nil {
		return "localhost", err
	}
	return ip, nil
}

// https://stackoverflow.com/a/23558495/15807350
func getInternalIP() (string, error) {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "", errors.New("no internet connection")
	}
	defer conn.Close()
	localAddr := conn.LocalAddr().(*net.UDPAddr)
	return localAddr.IP.String(), nil
}

func GetPublicIP() (string, error) {
	resp, err := http.Get("https://api.ipify.org?format=text")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	ip, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if !checkIfIpAccessible(string(ip)) {
		return string(ip), errors.New("PORT is blocked by firewall")
	}
	return string(ip), nil
}

func checkIfIpAccessible(ip string) bool {
	conn, err := net.Dial("tcp", ip+":80")
	if err != nil {
		return false
	}
	defer conn.Close()
	return true
}

func stripInt(log *zap.Logger, a int) int {
	strA := strconv.Itoa(abs(a))
	lastDigits := strings.Replace(strA, "100", "", 1)
	result, err := strconv.Atoi(lastDigits)
	if err != nil {
		log.Sugar().Fatalln(err)
		return 0
	}
	return result
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
