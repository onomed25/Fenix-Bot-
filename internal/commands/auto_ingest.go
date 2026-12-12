package commands

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/autopost"
	"EverythingSuckz/fsb/internal/utils"

	"github.com/celestix/gotgproto/ext"
	"github.com/gotd/td/tg"
)

// autoIngestCandidate is the small, one-file payload sent to FenixFlix. The
// Fenixhub upload endpoint merges it with an existing title instead of
// replacing already stored streams.
type autoIngestCandidate struct {
	ID          string      `json:"id"`
	Type        string      `json:"type"`
	Streams     interface{} `json:"streams"`
	Colaborador string      `json:"colaborador"`
	Title       string      `json:"title,omitempty"`
	Year        string      `json:"year,omitempty"`
}

var (
	autoIMDbPattern    = regexp.MustCompile(`(?i)\b(tt\d{5,10})\b`)
	autoYearPattern    = regexp.MustCompile(`\b((?:19|20)\d{2})\b`)
	autoTitlePattern   = regexp.MustCompile(`(?im)(?:\*{1,2}\s*)?(?:t[ií]tulo|title|nome)(?:\s+imdb)?\s*\*{0,2}\s*[:=\-]\s*([^\n]+)`)
	autoQualityPattern = regexp.MustCompile(`(?i)\b(2160p|1080p|720p|480p|360p|4k)\b`)
	autoNoisePattern   = regexp.MustCompile(`(?i)\b(?:2160p|1080p|720p|480p|360p|4k|web[ ._-]?dl|web[ ._-]?rip|bluray|brrip|dvdrip|x26[45]|h\.?26[45]|hevc|avc|10bit|8bit|aac|ac3|dts|flac|mp3|dublado|dual[ ._-]?audio|legendado|pt[ ._-]?br|portugu[eê]s|latino|eng(?:lish)?|complete|proper|repack)\b`)
)

// HandleAutoIngestMessage prepares a FenixFlix entry for a video received in
// LOG_CHANNEL. It never guesses an IMDb ID: in review mode, uncertain files
// are reported to the configured review chat; in publish mode they are still
// withheld until their title can be matched exactly.
func HandleAutoIngestMessage(_ *ext.Context, u *ext.Update) error {
	if !config.ValueOf.AutoIngestEnabled || u.EffectiveMessage == nil {
		return nil
	}
	message := u.EffectiveMessage
	file, err := utils.FileFromMedia(message.Media)
	if err != nil || !isAutoIngestVideo(message.Media, file.MimeType) {
		return nil
	}

	caption := strings.TrimSpace(message.Text)
	candidate, reason := buildAutoIngestCandidate(message.ID, message.Media, file.FileName, caption)
	if reason != "" {
		reportAutoIngest(fmt.Sprintf("⚠️ Fenix automático: aguardando revisão\nArquivo: %s\nMotivo: %s", file.FileName, reason))
		return nil
	}

	payload, err := json.Marshal(candidate)
	if err != nil {
		return fmt.Errorf("creating automatic FenixFlix payload: %w", err)
	}
	if strings.TrimSpace(config.ValueOf.FenixFlixAPIURL) == "" || strings.TrimSpace(config.ValueOf.FenixFlixPassword) == "" {
		reportAutoIngest(fmt.Sprintf("⚠️ Fenix automático: item identificado, mas FENIXFLIX_API_URL ou FENIXFLIX_PASSWORD não foi configurado.\n%s (%s)", candidate.Title, candidate.ID))
		return nil
	}

	apiURL := config.ValueOf.FenixFlixAPIURL
	status := "publicado"
	if config.ValueOf.AutoIngestMode == "review" {
		apiURL = withQueryValue(apiURL, "force_pendente", "true")
		status = "enviado para revisão no Fenixhub"
	}
	if err := uploadToFenixFlix(apiURL, candidate.ID, string(payload), config.ValueOf.FenixFlixPassword); err != nil {
		return fmt.Errorf("uploading automatic FenixFlix candidate %s: %w", candidate.ID, err)
	}
	reportAutoIngest(fmt.Sprintf("✅ Fenix automático: %s\n%s (%s)\n%s", status, candidate.Title, candidate.ID, file.FileName))
	return nil
}

func buildAutoIngestCandidate(messageID int, media tg.MessageMediaClass, fileName, caption string) (autoIngestCandidate, string) {
	title, year := extractAutoTitle(fileName, caption)
	contentType := "movie"
	season, episode, _ := DetectSeasonAndEpisode(fileName, caption)
	if season > 0 && episode > 0 {
		contentType = "series"
	}

	imdbID := ""
	if match := autoIMDbPattern.FindStringSubmatch(fileName + "\n" + caption); len(match) > 1 {
		imdbID = strings.ToLower(match[1])
		if knownTitle, err := fetchCinemetaDetails(contentType, imdbID); err == nil {
			title = knownTitle
		}
	} else {
		if title == "" {
			return autoIngestCandidate{}, "não encontrei título nem ID IMDb na legenda ou no nome do arquivo"
		}
		match, reason := findExactCinemetaMatch(contentType, title, year)
		if reason != "" {
			return autoIngestCandidate{}, reason
		}
		imdbID = match.ID
		title = match.Name
		if year == "" {
			year = match.Year
		}
	}

	if !isPublicStreamHost(config.ValueOf.Host) {
		return autoIngestCandidate{}, "HOST precisa ser uma URL pública (por exemplo https://stream.exemplo.com) antes de gerar links do Stremio"
	}
	link, err := autoStreamLink(messageID, media)
	if err != nil {
		return autoIngestCandidate{}, err.Error()
	}
	audio := detectAutoAudio(fileName + "\n" + caption)
	quality := detectAutoQuality(media, fileName)
	stream := StreamObj{
		URL:         link,
		Name:        audio + "\n" + quality,
		Colaborador: autoIngestColaborador(),
	}

	candidate := autoIngestCandidate{
		ID:          imdbID,
		Type:        contentType,
		Colaborador: autoIngestColaborador(),
		Title:       title,
		Year:        year,
	}
	if contentType == "series" {
		if season <= 0 || episode <= 0 {
			return autoIngestCandidate{}, "a série não possui temporada e episódio reconhecíveis (ex.: S01E02)"
		}
		candidate.Streams = map[string]map[string][]StreamObj{
			strconv.Itoa(season): {
				strconv.Itoa(episode): {stream},
			},
		}
	} else {
		candidate.Streams = []StreamObj{stream}
	}
	return candidate, ""
}

func isAutoIngestVideo(media tg.MessageMediaClass, mimeType string) bool {
	if strings.Contains(strings.ToLower(mimeType), "video") {
		return true
	}
	docMedia, ok := media.(*tg.MessageMediaDocument)
	if !ok || docMedia.Document == nil {
		return false
	}
	doc, ok := docMedia.Document.AsNotEmpty()
	if !ok {
		return false
	}
	for _, attr := range doc.Attributes {
		if _, ok := attr.(*tg.DocumentAttributeVideo); ok {
			return true
		}
	}
	return false
}

func autoStreamLink(messageID int, media tg.MessageMediaClass) (string, error) {
	file, err := utils.FileFromMedia(media)
	if err != nil {
		return "", err
	}
	fullHash := utils.PackFile(file.FileName, file.FileSize, file.MimeType, file.ID)
	hash := utils.GetShortHash(fullHash)
	return strings.TrimRight(config.ValueOf.Host, "/") + fmt.Sprintf("/stream/%d?hash=%s&d=true", messageID, hash), nil
}

func findExactCinemetaMatch(contentType, title, year string) (CinemetaSearchResult, string) {
	results, err := queryCinemetaCatalog(contentType, title)
	if err != nil {
		return CinemetaSearchResult{}, "não consegui consultar o catálogo Cinemeta: " + err.Error()
	}
	wantTitle := normalizeAutoTitle(title)
	for _, result := range results {
		if normalizeAutoTitle(result.Name) != wantTitle {
			continue
		}
		if year != "" && !strings.Contains(result.Year, year) {
			continue
		}
		return result, ""
	}
	return CinemetaSearchResult{}, "não foi possível confirmar com segurança o título/ano no Cinemeta"
}

func extractAutoTitle(fileName, caption string) (string, string) {
	for _, text := range []string{caption, fileName} {
		if match := autoIMDbPattern.FindStringSubmatch(text); len(match) > 1 {
			// An explicit IMDb ID is enough for the metadata lookup; a title is optional.
			return "", extractAutoYear(text)
		}
	}
	if match := autoTitlePattern.FindStringSubmatch(caption); len(match) > 1 {
		title := cleanAutoTitle(match[1])
		if title != "" {
			return title, extractAutoYear(match[1] + "\n" + caption)
		}
	}
	for _, line := range strings.Split(caption, "\n") {
		line = cleanAutoTitle(line)
		if len([]rune(line)) >= 2 && !strings.Contains(strings.ToLower(line), "qualidade") && !strings.Contains(strings.ToLower(line), "áudio") {
			return line, extractAutoYear(caption)
		}
	}
	return cleanAutoTitle(strings.TrimSuffix(fileName, "."+fileExtension(fileName))), extractAutoYear(fileName)
}

func fileExtension(name string) string {
	last := strings.LastIndex(name, ".")
	if last < 0 || last == len(name)-1 {
		return ""
	}
	return name[last+1:]
}

func cleanAutoTitle(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "_", " ")
	value = strings.ReplaceAll(value, ".", " ")
	value = autoTitlePattern.ReplaceAllString(value, "$1")
	value = autoNoisePattern.ReplaceAllString(value, " ")
	value = autoIMDbPattern.ReplaceAllString(value, " ")
	value = autoYearPattern.ReplaceAllString(value, " ")
	value = sePatternRegex.ReplaceAllString(value, " ")
	value = xPatternRegex.ReplaceAllString(value, " ")
	value = strings.TrimSpace(strings.Trim(value, "-–—|: [](){}*#"))
	return strings.Join(strings.Fields(value), " ")
}

func extractAutoYear(value string) string {
	if match := autoYearPattern.FindStringSubmatch(value); len(match) > 1 {
		return match[1]
	}
	return ""
}

func normalizeAutoTitle(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func detectAutoAudio(value string) string {
	v := strings.ToLower(value)
	switch {
	case strings.Contains(v, "dual audio") || strings.Contains(v, "dual-audio") || strings.Contains(v, "dual_audio"):
		return "Dual Áudio"
	case strings.Contains(v, "dublado") || strings.Contains(v, "pt-br") || strings.Contains(v, "ptbr") || strings.Contains(v, "português") || strings.Contains(v, "portugues"):
		return "Dublado"
	case strings.Contains(v, "legendado") || strings.Contains(v, "legenda"):
		return "Legendado"
	default:
		return "Áudio não informado"
	}
}

func detectAutoQuality(media tg.MessageMediaClass, fileName string) string {
	if quality := autoQualityFromMedia(media); quality != "" {
		return quality
	}
	if match := autoQualityPattern.FindStringSubmatch(strings.ToLower(fileName)); len(match) > 1 {
		if strings.EqualFold(match[1], "4k") {
			return "2160p"
		}
		return strings.ToLower(match[1])
	}
	return "Qualidade não informada"
}

func autoQualityFromMedia(media tg.MessageMediaClass) string {
	docMedia, ok := media.(*tg.MessageMediaDocument)
	if !ok || docMedia.Document == nil {
		return ""
	}
	doc, ok := docMedia.Document.AsNotEmpty()
	if !ok {
		return ""
	}
	for _, attr := range doc.Attributes {
		if video, ok := attr.(*tg.DocumentAttributeVideo); ok && video.H > 0 {
			if video.H >= 2160 {
				return "2160p"
			}
			return fmt.Sprintf("%dp", video.H)
		}
	}
	return ""
}

func autoIngestColaborador() string {
	if value := strings.TrimSpace(config.ValueOf.AutoIngestColaborador); value != "" {
		return value
	}
	return "Importação automática"
}

func isPublicStreamHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsUnspecified()
	}
	return true
}

func withQueryValue(rawURL, key, value string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	query := u.Query()
	query.Set(key, value)
	u.RawQuery = query.Encode()
	return u.String()
}

func reportAutoIngest(text string) {
	if strings.TrimSpace(config.ValueOf.AutoIngestReviewChat) == "" {
		utils.Logger.Named("AutoIngest").Warn(text)
		return
	}
	if err := autopost.SendText(config.ValueOf.BotToken, config.ValueOf.AutoIngestReviewChat, text, config.ValueOf.AutoPostSilent); err != nil {
		utils.Logger.Sugar().Warnf("Could not send automatic ingest review message: %v", err)
	}
}
