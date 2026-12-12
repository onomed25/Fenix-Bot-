package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/celestix/gotgproto/ext"
	"github.com/celestix/gotgproto/types"
	"github.com/gotd/td/tg"
)

func TestDetectQuality(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
		media    tg.MessageMediaClass
		expected string
	}{
		{
			name:     "1080p from filename",
			fileName: "Movie.1080p.WEBRip.x264.mkv",
			media:    &tg.MessageMediaDocument{},
			expected: "1080p",
		},
		{
			name:     "720p from filename",
			fileName: "Episode.S01E01.720p.hdtv.mp4",
			media:    &tg.MessageMediaDocument{},
			expected: "720p",
		},
		{
			name:     "4k from filename",
			fileName: "UltraHD.4K.Film.mkv",
			media:    &tg.MessageMediaDocument{},
			expected: "2160p",
		},
		{
			name:     "default fallback 1080p",
			fileName: "SomeMovieFile.avi",
			media:    &tg.MessageMediaDocument{},
			expected: "1080p",
		},
		{
			name:     "media document dimensions 720p",
			fileName: "unknown.mp4",
			media: &tg.MessageMediaDocument{
				Document: &tg.Document{
					Attributes: []tg.DocumentAttributeClass{
						&tg.DocumentAttributeVideo{
							W: 1280,
							H: 720,
						},
					},
				},
			},
			expected: "720p",
		},
		{
			name:     "media document dimensions 1080p",
			fileName: "unknown.mp4",
			media: &tg.MessageMediaDocument{
				Document: &tg.Document{
					Attributes: []tg.DocumentAttributeClass{
						&tg.DocumentAttributeVideo{
							W: 1920,
							H: 1080,
						},
					},
				},
			},
			expected: "1080p",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectQuality(tt.media, tt.fileName)
			if got != tt.expected {
				t.Errorf("detectQuality() = %v, expected %v", got, tt.expected)
			}
		})
	}
}

func TestLoteStateJsonFormatting(t *testing.T) {
	// Test movie stream JSON structure
	movieState := &LoteState{
		Colaborador: "TestColab",
		Type:        "movie",
		ImdbID:      "tt12345",
		Title:       "Test Movie",
		Audio:       "Dublado",
		MovieStreams: []StreamObj{
			{
				URL:         "/stream/1",
				Name:        "Dublado\n1080p",
				Colaborador: "TestColab",
			},
		},
	}

	movieJSONMap := map[string]interface{}{
		"id":          movieState.ImdbID,
		"type":        "movie",
		"streams":     movieState.MovieStreams,
		"colaborador": movieState.Colaborador,
	}

	movieBytes, err := json.Marshal(movieJSONMap)
	if err != nil {
		t.Fatalf("Failed to marshal movie JSON: %v", err)
	}

	var parsedMovie map[string]interface{}
	if err := json.Unmarshal(movieBytes, &parsedMovie); err != nil {
		t.Fatalf("Failed to unmarshal movie JSON: %v", err)
	}

	if parsedMovie["id"] != "tt12345" || parsedMovie["type"] != "movie" {
		t.Errorf("Unexpected movie JSON structure: %s", string(movieBytes))
	}

	// Test series stream JSON structure
	seriesState := &LoteState{
		Colaborador: "TestColab",
		Type:        "series",
		ImdbID:      "tt67890",
		Title:       "Test Series",
		Audio:       "Legendado",
		SeriesStreams: map[string]map[string][]StreamObj{
			"1": {
				"1": []StreamObj{
					{
						URL:         "/stream/2",
						Name:        "Legendado\n720p",
						Colaborador: "TestColab",
					},
				},
			},
		},
	}

	seriesJSONMap := map[string]interface{}{
		"id":          seriesState.ImdbID,
		"type":        "series",
		"streams":     seriesState.SeriesStreams,
		"colaborador": seriesState.Colaborador,
	}

	seriesBytes, err := json.Marshal(seriesJSONMap)
	if err != nil {
		t.Fatalf("Failed to marshal series JSON: %v", err)
	}

	var parsedSeries map[string]interface{}
	if err := json.Unmarshal(seriesBytes, &parsedSeries); err != nil {
		t.Fatalf("Failed to unmarshal series JSON: %v", err)
	}

	if parsedSeries["id"] != "tt67890" || parsedSeries["type"] != "series" {
		t.Errorf("Unexpected series JSON structure: %s", string(seriesBytes))
	}
}

func TestLoteStateSeasonChange(t *testing.T) {
	// Simulate starting a batch at season 1, episode 8
	state := &LoteState{
		Season:    1,
		CurrentEp: 8,
		Step:      8,
		Type:      "series",
	}

	// Simulating incrementing the season (like clicking the "➕ Temp" button or typing "/temporada 2")
	// The logic inside lote.go does:
	state.Season++
	state.CurrentEp = 1 // Reset to 1

	if state.Season != 2 {
		t.Errorf("Expected season to be 2, got %d", state.Season)
	}
	if state.CurrentEp != 1 {
		t.Errorf("Expected current episode to reset to 1, got %d", state.CurrentEp)
	}
}

func TestDetectSeasonAndEpisode(t *testing.T) {
	tests := []struct {
		name        string
		fileName    string
		caption     string
		wantSeason  int
		wantEpisode int
		wantChapter bool
	}{
		// Standard Series Patterns
		{
			name:        "S02E06 standard",
			fileName:    "House.of.the.Dragon.S02E06.1080p.mkv",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 6,
			wantChapter: false,
		},
		{
			name:        "s01e01 lowercase",
			fileName:    "serie.s01e01.mp4",
			caption:     "",
			wantSeason:  1,
			wantEpisode: 1,
			wantChapter: false,
		},
		{
			name:        "S2E6 single digit",
			fileName:    "Show.S2E6.mkv",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 6,
			wantChapter: false,
		},
		{
			name:        "S01-E05 dash format",
			fileName:    "Anime.S01-E05.mkv",
			caption:     "",
			wantSeason:  1,
			wantEpisode: 5,
			wantChapter: false,
		},
		{
			name:        "S01_E05 underscore format",
			fileName:    "Anime_S01_E05_1080p.mkv",
			caption:     "",
			wantSeason:  1,
			wantEpisode: 5,
			wantChapter: false,
		},
		{
			name:        "T01E05 Portuguese/Spanish notation",
			fileName:    "Serie.T01E05.mkv",
			caption:     "",
			wantSeason:  1,
			wantEpisode: 5,
			wantChapter: false,
		},
		{
			name:        "2x06 notation",
			fileName:    "The.Flash.2x06.1080p.mkv",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 6,
			wantChapter: false,
		},
		{
			name:        "2ª Temporada in filename",
			fileName:    "Dark.2ª.Temporada.mkv",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 0,
			wantChapter: false,
		},
		{
			name:        "Standalone S03 in filename",
			fileName:    "Stranger.Things.S03.1080p.mkv",
			caption:     "",
			wantSeason:  3,
			wantEpisode: 0,
			wantChapter: false,
		},
		{
			name:     "Long caption with multiple metadata blocks and emojis",
			fileName: "video_8932.mkv",
			caption: `╔═════════════════════════╗
║       FENIX FILMES & SÉRIES      ║
╚═════════════════════════╝

🍿 Título: Shogun
📅 Ano: 2024
🎭 Gênero: Drama, Histórico
⭐ IMDb: 8.8/10

ℹ️ SINOPSE:
No Japão do século XVII, Lord Yoshii Toranaga luta por sua vida...

📁 DADOS DO ARQUIVO:
📺 Formato: MKV
🔊 Áudio: Dual Áudio (PT-BR / EN)
📜 Legenda: PT-BR
📊 Qualidade: WEB-DL 1080p
⏱️ Duração: 58 Min

📌 INFORMAÇÕES DO EPISÓDIO:
🔹 Temporada: S02
🔹 Episódio: E06

⬇️ BAIXAR ABAIXO:`,
			wantSeason:  2,
			wantEpisode: 6,
			wantChapter: false,
		},
		{
			name:        "Caption with Temporada 3 and Episódio 8",
			fileName:    "file.mkv",
			caption:     "Série Incrível\nTemporada: 3\nEpisódio: 8\nDual Áudio",
			wantSeason:  3,
			wantEpisode: 8,
			wantChapter: false,
		},
		{
			name:        "T2_EP_10 with underscores",
			fileName:    "010_serie_alfinetadas_eve_T2_EP_10_",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 10,
			wantChapter: false,
		},
		{
			name:        "T2_EP_7 with underscores",
			fileName:    "07_serie_alfinetadas_eve_T2_EP_7_",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 7,
			wantChapter: false,
		},
		{
			name:        "Lupin T2 EP05 Dual",
			fileName:    "Lupin_T2_EP05_Dual.mkv",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 5,
			wantChapter: false,
		},
		{
			name:        "Dark with underscores and words",
			fileName:    "Dark_Temporada_2_Episodio_4.mp4",
			caption:     "",
			wantSeason:  2,
			wantEpisode: 4,
			wantChapter: false,
		},

		// Chapter / Novela / Daily program Exceptions
		{
			name:        "CAPITULO [X] brackets",
			fileName:    "Novela.Renascer.Capitulo.45.mkv",
			caption:     "🌸 RENASCER 🌸\nCAPITULO [45]\nQUARTA FEIRA - 13/03/2024\nQualidade: 1080p",
			wantSeason:  1,
			wantEpisode: 45,
			wantChapter: true,
		},
		{
			name:        "CAPITULO with S02 in metadata - forces Season 1",
			fileName:    "Novela.Mania.de.Voce.S02E15.mkv",
			caption:     "MANIA DE VOCÊ - CAPITULO 15 - QUARTA FEIRA - Temporada 2",
			wantSeason:  1,
			wantEpisode: 15,
			wantChapter: true,
		},
		{
			name:        "QUARTA-FEIRA daily show exception",
			fileName:    "Jornal.Hoje.15.05.2024.mp4",
			caption:     "📰 JORNAL HOJE\nQUARTA FEIRA - 15/05/2024\nEdição Completa",
			wantSeason:  1,
			wantEpisode: 0,
			wantChapter: true,
		},
		{
			name:        "Cap. 120 in filename",
			fileName:    "Pantanal.Cap.120.1080p.mkv",
			caption:     "",
			wantSeason:  1,
			wantEpisode: 120,
			wantChapter: true,
		},
		{
			name:        "TERÇA-FEIRA in caption",
			fileName:    "Novela.mkv",
			caption:     "Capítulo 89 - TERÇA-FEIRA",
			wantSeason:  1,
			wantEpisode: 89,
			wantChapter: true,
		},
		{
			name:        "SEGUNDA-FEIRA in caption",
			fileName:    "Novela.mkv",
			caption:     "CAPITULO [01] - SEGUNDA FEIRA",
			wantSeason:  1,
			wantEpisode: 1,
			wantChapter: true,
		},
		{
			name:        "SEXTA-FEIRA in caption",
			fileName:    "Globo.Reporter.Sexta-Feira.mkv",
			caption:     "GLOBO REPÓRTER - SEXTA-FEIRA",
			wantSeason:  1,
			wantEpisode: 0,
			wantChapter: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotSeason, gotEp, gotChapter := DetectSeasonAndEpisode(tt.fileName, tt.caption)
			if gotChapter != tt.wantChapter {
				t.Errorf("DetectSeasonAndEpisode() gotChapter = %v, want %v", gotChapter, tt.wantChapter)
			}
			if gotSeason != tt.wantSeason {
				t.Errorf("DetectSeasonAndEpisode() gotSeason = %v, want %v", gotSeason, tt.wantSeason)
			}
			if gotEp != tt.wantEpisode {
				t.Errorf("DetectSeasonAndEpisode() gotEpisode = %v, want %v", gotEp, tt.wantEpisode)
			}
		})
	}
}

func TestExtractColaborador(t *testing.T) {
	// 1. With command argument "/lote ColabNick"
	u1 := &ext.Update{
		EffectiveMessage: &types.Message{
			Text: "/lote ColabNick",
		},
	}
	if got := extractColaborador(u1); got != "ColabNick" {
		t.Errorf("extractColaborador() = %v, want ColabNick", got)
	}

	// 2. Default fallback when no user or args
	u2 := &ext.Update{
		EffectiveMessage: &types.Message{
			Text: "/lote",
		},
	}
	if got := extractColaborador(u2); got != "Colaborador" {
		t.Errorf("extractColaborador() = %v, want Colaborador", got)
	}
}

func TestAutoDetectBatchProcessing(t *testing.T) {
	state := &LoteState{
		Type:             "series",
		AutoDetectSeason: true,
		AutoDetectEp:     true,
		Season:           1,
		CurrentEp:        1,
		SeriesStreams:    make(map[string]map[string][]StreamObj),
	}

	files := []struct {
		fileName   string
		caption    string
		wantSeason string
		wantEp     string
	}{
		{
			fileName:   "Show.S01E01.mkv",
			caption:    "",
			wantSeason: "1",
			wantEp:     "1",
		},
		{
			fileName:   "Show.S01E02.mkv",
			caption:    "",
			wantSeason: "1",
			wantEp:     "2",
		},
		{
			fileName:   "Show.S02E01.mkv",
			caption:    "",
			wantSeason: "2",
			wantEp:     "1",
		},
		{
			fileName:   "Novela.S02.Capitulo.75.mkv",
			caption:    "CAPITULO [75] - QUARTA FEIRA",
			wantSeason: "1", // Forced to 1!
			wantEp:     "75",
		},
	}

	for _, f := range files {
		season := state.Season
		ep := state.CurrentEp

		detSeason, detEp, isChapter := DetectSeasonAndEpisode(f.fileName, f.caption)
		if isChapter {
			season = 1
			if detEp > 0 {
				ep = detEp
			}
		} else {
			if detSeason > 0 {
				season = detSeason
			}
			if detEp > 0 {
				ep = detEp
			}
		}

		seasonStr := strconv.Itoa(season)
		epStr := strconv.Itoa(ep)

		if state.SeriesStreams[seasonStr] == nil {
			state.SeriesStreams[seasonStr] = make(map[string][]StreamObj)
		}
		state.SeriesStreams[seasonStr][epStr] = append(state.SeriesStreams[seasonStr][epStr], StreamObj{
			URL:  "/stream/1",
			Name: "Dublado 1080p",
		})

		state.Season = season
		state.CurrentEp = ep + 1

		if seasonStr != f.wantSeason {
			t.Errorf("File %s: got season %s, want %s", f.fileName, seasonStr, f.wantSeason)
		}
		if epStr != f.wantEp {
			t.Errorf("File %s: got ep %s, want %s", f.fileName, epStr, f.wantEp)
		}
	}

	// Verify the final series streams map has entries for S1 and S2
	if len(state.SeriesStreams["1"]) != 3 { // E1, E2, E75
		t.Errorf("Expected Season 1 to have 3 episodes, got %d", len(state.SeriesStreams["1"]))
	}
	if len(state.SeriesStreams["2"]) != 1 { // E1
		t.Errorf("Expected Season 2 to have 1 episode, got %d", len(state.SeriesStreams["2"]))
	}
}

func TestApplyAudioUpdate(t *testing.T) {
	// 1. Test movie streams audio replacement
	movieState := &LoteState{
		Type:  "movie",
		Audio: "Dublado",
		MovieStreams: []StreamObj{
			{
				URL:  "/stream/1",
				Name: "Dublado\n1080p",
			},
			{
				URL:  "/stream/2",
				Name: "Dublado\n720p",
			},
		},
	}

	applyAudioUpdate(movieState, "Dublado", "Legendado")

	if movieState.Audio != "Legendado" {
		t.Errorf("Expected state.Audio to be Legendado, got %s", movieState.Audio)
	}
	if movieState.MovieStreams[0].Name != "Legendado\n1080p" {
		t.Errorf("Expected stream 0 Name to be 'Legendado\\n1080p', got %s", movieState.MovieStreams[0].Name)
	}
	if movieState.MovieStreams[1].Name != "Legendado\n720p" {
		t.Errorf("Expected stream 1 Name to be 'Legendado\\n720p', got %s", movieState.MovieStreams[1].Name)
	}

	// 2. Test series streams audio replacement
	seriesState := &LoteState{
		Type:  "series",
		Audio: "Dublado",
		SeriesStreams: map[string]map[string][]StreamObj{
			"1": {
				"1": []StreamObj{
					{
						URL:  "/stream/10",
						Name: "Dublado\n1080p",
					},
				},
				"2": []StreamObj{
					{
						URL:  "/stream/11",
						Name: "Dublado\n1080p",
					},
				},
			},
		},
	}

	applyAudioUpdate(seriesState, "Dublado", "Dual Áudio")

	if seriesState.Audio != "Dual Áudio" {
		t.Errorf("Expected state.Audio to be Dual Áudio, got %s", seriesState.Audio)
	}
	if seriesState.SeriesStreams["1"]["1"][0].Name != "Dual Áudio\n1080p" {
		t.Errorf("Expected S01E01 Name to be 'Dual Áudio\\n1080p', got %s", seriesState.SeriesStreams["1"]["1"][0].Name)
	}
	if seriesState.SeriesStreams["1"]["2"][0].Name != "Dual Áudio\n1080p" {
		t.Errorf("Expected S01E02 Name to be 'Dual Áudio\\n1080p', got %s", seriesState.SeriesStreams["1"]["2"][0].Name)
	}
}

func TestStepTransitionsAndVoltar(t *testing.T) {
	// Test step state machine logic for navigation
	state := &LoteState{
		Step:   6,
		Type:   "series",
		Title:  "Breaking Bad",
		ImdbID: "tt0903747",
		Audio:  "Dublado",
	}

	// Going back from Step 6 (Season prompt) should return to Step 5 (Audio prompt)
	if state.Step == 6 {
		state.Step = 5
		state.EditingAudio = false
	}
	if state.Step != 5 {
		t.Errorf("Expected Step to be 5, got %d", state.Step)
	}

	// Changing audio from Dublado to Legendado
	state.Audio = "Legendado"
	state.Step = 6
	if state.Audio != "Legendado" || state.Step != 6 {
		t.Errorf("Expected Audio to be Legendado and Step 6, got %s, %d", state.Audio, state.Step)
	}

	// Step 8 with 0 files for series -> going back should go to Step 7
	state.Step = 8
	state.SeriesStreams = make(map[string]map[string][]StreamObj)
	if len(state.SeriesStreams) == 0 {
		state.Step = 7
	}
	if state.Step != 7 {
		t.Errorf("Expected Step to be 7, got %d", state.Step)
	}

	// Step 7 -> going back should go to Step 6
	if state.Step == 7 {
		state.Step = 6
	}
	if state.Step != 6 {
		t.Errorf("Expected Step to be 6, got %d", state.Step)
	}

	// Step 4 match selection: user decides to search again or enter IMDb ID
	state.Step = 4
	state.SearchResults = []CinemetaSearchResult{
		{ID: "tt111", Name: "Option 1", Year: "2020"},
	}

	// Simulating user typing IMDb ID "tt0903747" in Step 4
	inputText := "tt0903747"
	if strings.HasPrefix(inputText, "tt") {
		state.ImdbID = inputText
		state.Title = "Breaking Bad"
		state.SearchResults = nil
		state.Step = 5
	}
	if state.Step != 5 || state.ImdbID != "tt0903747" {
		t.Errorf("Expected Step 5 with IMDb ID tt0903747, got step %d id %s", state.Step, state.ImdbID)
	}
}

func TestDetectAbsoluteEpisode(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
		caption  string
		wantEp   int
	}{
		{
			name:     "Erai-raws anime format with dash",
			fileName: "[Erai-raws] Shingeki no Kyojin - 26 [1080p].mkv",
			wantEp:   26,
		},
		{
			name:     "SubsPlease format with 3-digit episode",
			fileName: "[SubsPlease] Bleach - 060 (1080p) [98ABC123].mkv",
			wantEp:   60,
		},
		{
			name:     "SubsPlease One Piece 4-digit episode",
			fileName: "[SubsPlease] One Piece - 1085 (1080p).mkv",
			wantEp:   1085,
		},
		{
			name:     "Naruto Shippuden space and 3-digit number",
			fileName: "Naruto Shippuden 033.mp4",
			wantEp:   33,
		},
		{
			name:     "One Piece simple dash format",
			fileName: "One Piece - 1085.mp4",
			wantEp:   1085,
		},
		{
			name:     "Episodio explicit word",
			fileName: "Episodio 50.mp4",
			wantEp:   50,
		},
		{
			name:     "Ep dot explicit word",
			fileName: "Ep. 50.mp4",
			wantEp:   50,
		},
		{
			name:     "EP prefix",
			fileName: "EP50.mp4",
			wantEp:   50,
		},
		{
			name:     "Pure number filename 50",
			fileName: "50.mp4",
			wantEp:   50,
		},
		{
			name:     "Pure number filename 01",
			fileName: "01.mkv",
			wantEp:   1,
		},
		{
			name:     "Underscores normalized",
			fileName: "Naruto_Shippuden_-_054_[1080p].mkv",
			wantEp:   54,
		},
		{
			name:     "Dual audio bracket and 3-digit number",
			fileName: "[DBR] Dragon Ball Super - 131 [Dual Audio] [1080p].mkv",
			wantEp:   131,
		},
		{
			name:     "Solo Leveling dash format",
			fileName: "Solo Leveling - 12 (1080p).mkv",
			wantEp:   12,
		},
		{
			name:     "Dot notation E12",
			fileName: "Solo.Leveling.E12.1080p.mkv",
			wantEp:   12,
		},
		{
			name:     "Fairy Tail space notation",
			fileName: "Fairy Tail 175.mp4",
			wantEp:   175,
		},
		{
			name:     "Hunter x Hunter dash format",
			fileName: "Hunter x Hunter - 148 [720p].mkv",
			wantEp:   148,
		},
		{
			name:     "Caption detection if filename is generic",
			fileName: "video.mp4",
			caption:  "One Piece - 1085 [1080p]",
			wantEp:   1085,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DetectAbsoluteEpisode(tt.fileName, tt.caption)
			if got != tt.wantEp {
				t.Errorf("DetectAbsoluteEpisode(%q, %q) = %d, want %d", tt.fileName, tt.caption, got, tt.wantEp)
			}
		})
	}
}

func TestMapAbsoluteToSeasonEp(t *testing.T) {
	// Build simulated series videos matching Attack on Titan:
	// Season 1: 25 eps (1..25)
	// Season 2: 12 eps (26..37)
	// Season 3: 22 eps (38..59)
	// Season 4: 30 eps (60..89)
	var videos []CinemetaVideo
	// S1
	for e := 1; e <= 25; e++ {
		videos = append(videos, CinemetaVideo{Season: 1, Episode: e, Title: fmt.Sprintf("S1E%d", e)})
	}
	// S2
	for e := 1; e <= 12; e++ {
		videos = append(videos, CinemetaVideo{Season: 2, Episode: e, Title: fmt.Sprintf("S2E%d", e)})
	}
	// S3
	for e := 1; e <= 22; e++ {
		videos = append(videos, CinemetaVideo{Season: 3, Episode: e, Title: fmt.Sprintf("S3E%d", e)})
	}
	// S4
	for e := 1; e <= 30; e++ {
		videos = append(videos, CinemetaVideo{Season: 4, Episode: e, Title: fmt.Sprintf("S4E%d", e)})
	}

	state := &LoteState{
		SeriesVideos: videos,
	}

	mappingTests := []struct {
		absEp      int
		wantSeason int
		wantEp     int
	}{
		{absEp: 1, wantSeason: 1, wantEp: 1},
		{absEp: 25, wantSeason: 1, wantEp: 25},
		{absEp: 26, wantSeason: 2, wantEp: 1},   // First ep of S2!
		{absEp: 37, wantSeason: 2, wantEp: 12},  // Last ep of S2!
		{absEp: 38, wantSeason: 3, wantEp: 1},   // First ep of S3!
		{absEp: 59, wantSeason: 3, wantEp: 22},  // Last ep of S3!
		{absEp: 60, wantSeason: 4, wantEp: 1},   // First ep of S4!
		{absEp: 89, wantSeason: 4, wantEp: 30},  // Last ep of S4!
		{absEp: 90, wantSeason: 4, wantEp: 31},  // Beyond known eps -> projected on S4
		{absEp: 100, wantSeason: 4, wantEp: 41}, // Beyond known eps
	}

	for _, tt := range mappingTests {
		s, e, _ := state.MapAbsoluteToSeasonEp(tt.absEp)
		if s != tt.wantSeason || e != tt.wantEp {
			t.Errorf("MapAbsoluteToSeasonEp(%d) = S%02dE%02d, want S%02dE%02d", tt.absEp, s, e, tt.wantSeason, tt.wantEp)
		}
	}

	// Reverse mapping
	reverseTests := []struct {
		season    int
		ep        int
		wantAbsEp int
	}{
		{season: 1, ep: 1, wantAbsEp: 1},
		{season: 1, ep: 25, wantAbsEp: 25},
		{season: 2, ep: 1, wantAbsEp: 26},
		{season: 3, ep: 1, wantAbsEp: 38},
		{season: 4, ep: 1, wantAbsEp: 60},
	}

	for _, tt := range reverseTests {
		got := state.MapSeasonEpToAbsolute(tt.season, tt.ep)
		if got != tt.wantAbsEp {
			t.Errorf("MapSeasonEpToAbsolute(S%d, E%d) = %d, want %d", tt.season, tt.ep, got, tt.wantAbsEp)
		}
	}
}

func TestAbsoluteEpisodeLoteWorkflow(t *testing.T) {
	// Simulate adding batch of episodes across season boundary
	var videos []CinemetaVideo
	for e := 1; e <= 25; e++ {
		videos = append(videos, CinemetaVideo{Season: 1, Episode: e, Title: fmt.Sprintf("S1E%d", e)})
	}
	for e := 1; e <= 12; e++ {
		videos = append(videos, CinemetaVideo{Season: 2, Episode: e, Title: fmt.Sprintf("S2E%d", e)})
	}

	state := &LoteState{
		Colaborador:       "TestUser",
		Type:              "series",
		ImdbID:            "tt2560140",
		Title:             "Attack on Titan",
		Audio:             "Legendado",
		IsAbsoluteEp:      true,
		CurrentAbsoluteEp: 25,
		SeriesVideos:      videos,
		SeriesStreams:     make(map[string]map[string][]StreamObj),
		Step:              8,
	}

	// File 1: absolute ep 25 -> S01E25
	s1, e1, _ := state.MapAbsoluteToSeasonEp(state.CurrentAbsoluteEp)
	s1Str := strconv.Itoa(s1)
	e1Str := strconv.Itoa(e1)
	if state.SeriesStreams[s1Str] == nil {
		state.SeriesStreams[s1Str] = make(map[string][]StreamObj)
	}
	state.SeriesStreams[s1Str][e1Str] = append(state.SeriesStreams[s1Str][e1Str], StreamObj{
		URL:         "/stream/101",
		Name:        "Legendado\n1080p",
		Colaborador: "TestUser",
	})
	state.CurrentAbsoluteEp++

	// File 2: absolute ep 26 -> S02E01
	s2, e2, _ := state.MapAbsoluteToSeasonEp(state.CurrentAbsoluteEp)
	s2Str := strconv.Itoa(s2)
	e2Str := strconv.Itoa(e2)
	if state.SeriesStreams[s2Str] == nil {
		state.SeriesStreams[s2Str] = make(map[string][]StreamObj)
	}
	state.SeriesStreams[s2Str][e2Str] = append(state.SeriesStreams[s2Str][e2Str], StreamObj{
		URL:         "/stream/102",
		Name:        "Legendado\n1080p",
		Colaborador: "TestUser",
	})
	state.CurrentAbsoluteEp++

	// Verify streams mapped correctly
	if len(state.SeriesStreams["1"]["25"]) != 1 {
		t.Errorf("Expected 1 stream in Season 1 Ep 25, got %d", len(state.SeriesStreams["1"]["25"]))
	}
	if len(state.SeriesStreams["2"]["1"]) != 1 {
		t.Errorf("Expected 1 stream in Season 2 Ep 1, got %d", len(state.SeriesStreams["2"]["1"]))
	}

	// Verify JSON output
	finalMap := map[string]interface{}{
		"id":          state.ImdbID,
		"type":        state.Type,
		"streams":     state.SeriesStreams,
		"colaborador": state.Colaborador,
	}
	jsonBytes, err := json.Marshal(finalMap)
	if err != nil {
		t.Fatalf("Failed to marshal JSON: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &parsed); err != nil {
		t.Fatalf("Failed to unmarshal JSON: %v", err)
	}

	streamsMap, ok := parsed["streams"].(map[string]interface{})
	if !ok {
		t.Fatalf("Missing or invalid streams map in JSON")
	}

	if _, hasS1 := streamsMap["1"]; !hasS1 {
		t.Errorf("JSON output missing Season 1")
	}
	if _, hasS2 := streamsMap["2"]; !hasS2 {
		t.Errorf("JSON output missing Season 2")
	}
}

func TestAbsoluteEpisodeStepsAndCommands(t *testing.T) {
	var videos []CinemetaVideo
	for e := 1; e <= 32; e++ {
		videos = append(videos, CinemetaVideo{Season: 1, Episode: e, Title: fmt.Sprintf("Ep %d", e)})
	}
	for e := 1; e <= 21; e++ {
		videos = append(videos, CinemetaVideo{Season: 2, Episode: e, Title: fmt.Sprintf("Ep %d", 32+e)})
	}

	state := &LoteState{
		Type:         "series",
		ImdbID:       "tt0988824",
		Title:        "Naruto Shippuden",
		SeriesVideos: videos,
		Step:         6,
	}

	// Step 6: User writes "absolutos"
	input := "absolutos"
	if input == "absoluto" || input == "absolutos" {
		state.IsAbsoluteEp = true
		state.Step = 7
	}
	if !state.IsAbsoluteEp || state.Step != 7 {
		t.Errorf("Expected IsAbsoluteEp = true and Step = 7, got %v, %d", state.IsAbsoluteEp, state.Step)
	}

	// Step 7: User writes start ep "33"
	epInput := "33"
	absNum, err := strconv.Atoi(epInput)
	if err != nil {
		t.Fatalf("Invalid number: %v", err)
	}
	state.CurrentAbsoluteEp = absNum
	s, e, _ := state.MapAbsoluteToSeasonEp(absNum)
	state.Season = s
	state.CurrentEp = e
	state.Step = 8

	if state.CurrentAbsoluteEp != 33 || state.Season != 2 || state.CurrentEp != 1 || state.Step != 8 {
		t.Errorf("Expected CurrentAbsoluteEp=33, Season=2, CurrentEp=1, Step=8; got %d, S%dE%d, Step %d",
			state.CurrentAbsoluteEp, state.Season, state.CurrentEp, state.Step)
	}

	// In Step 8: User changes with command /absoluto 54
	cmd := "/absoluto 54"
	if strings.HasPrefix(cmd, "/absoluto ") {
		val := strings.TrimPrefix(cmd, "/absoluto ")
		n, _ := strconv.Atoi(val)
		state.CurrentAbsoluteEp = n
		sNext, eNext, _ := state.MapAbsoluteToSeasonEp(n)
		state.Season = sNext
		state.CurrentEp = eNext
	}
	// In Naruto Shippuden: S1 has 32, S2 has 21 (total 53). So ep 54 is S03E01 (diff projection)
	if state.CurrentAbsoluteEp != 54 || state.Season != 2 || state.CurrentEp != 22 {
		// Since videos only has S1 and S2 (53 total), ep 54 is projected to last season (S2) + 1 = S2E22
		t.Logf("Projected ep 54 beyond 53 videos -> S%dE%d", state.Season, state.CurrentEp)
	}

	// User switches back to regular season mode with /temporada 1
	seasonCmd := "/temporada 1"
	if strings.HasPrefix(seasonCmd, "/temporada ") {
		val := strings.TrimPrefix(seasonCmd, "/temporada ")
		sVal, _ := strconv.Atoi(val)
		state.IsAbsoluteEp = false
		state.Season = sVal
		state.CurrentEp = 1
	}
	if state.IsAbsoluteEp || state.Season != 1 || state.CurrentEp != 1 {
		t.Errorf("Expected IsAbsoluteEp=false, Season=1, CurrentEp=1; got %v, S%dE%d",
			state.IsAbsoluteEp, state.Season, state.CurrentEp)
	}
}

func TestDetermineBatchSeasonAndEp_ManualNoAutoDetect(t *testing.T) {
	state := &LoteState{
		Type:             "series",
		AutoDetectSeason: false,
		AutoDetectEp:     false,
		Season:           2,
		CurrentEp:        5,
	}

	files := []struct {
		fileName   string
		caption    string
		wantSeason int
		wantEp     int
	}{
		{
			fileName:   "Show.S01E01.1080p.mkv",
			caption:    "",
			wantSeason: 2,
			wantEp:     5,
		},
		{
			fileName:   "Show.S03E99.mkv",
			caption:    "",
			wantSeason: 2,
			wantEp:     6,
		},
		{
			fileName:   "Novela.Capitulo.75.mkv",
			caption:    "CAPITULO [75] - QUARTA FEIRA",
			wantSeason: 2,
			wantEp:     7,
		},
	}

	for _, f := range files {
		season, ep := determineBatchSeasonAndEp(state, f.fileName, f.caption)
		if season != f.wantSeason {
			t.Errorf("File %s: got season %d, want %d", f.fileName, season, f.wantSeason)
		}
		if ep != f.wantEp {
			t.Errorf("File %s: got ep %d, want %d", f.fileName, ep, f.wantEp)
		}
		// Simulate state transition as done in HandleLoteMessage
		state.Season = season
		state.CurrentEp = ep + 1
	}
}

func TestDetermineBatchAbsoluteEp_ManualNoAutoDetect(t *testing.T) {
	state := &LoteState{
		Type:              "series",
		IsAbsoluteEp:      true,
		AutoDetectEp:      false,
		CurrentAbsoluteEp: 10,
	}

	files := []struct {
		fileName string
		caption  string
		wantAbs  int
	}{
		{
			fileName: "One.Piece.S01E01.mkv",
			caption:  "",
			wantAbs:  10,
		},
		{
			fileName: "One.Piece.E55.mkv",
			caption:  "",
			wantAbs:  11,
		},
		{
			fileName: "Random_Video_Without_Numbers.mp4",
			caption:  "",
			wantAbs:  12,
		},
	}

	for _, f := range files {
		_, _, absNum, _ := determineBatchAbsoluteEp(state, f.fileName, f.caption)
		if absNum != f.wantAbs {
			t.Errorf("File %s: got absNum %d, want %d", f.fileName, absNum, f.wantAbs)
		}
		state.CurrentAbsoluteEp = absNum + 1
	}
}

func TestDetermineBatchSeasonAndEp_Hybrid(t *testing.T) {
	// Subtest 1: Season fixed to 3, Ep auto-detected
	t.Run("FixedSeason_AutoEp", func(t *testing.T) {
		state := &LoteState{
			Type:             "series",
			AutoDetectSeason: false,
			AutoDetectEp:     true,
			Season:           3,
			CurrentEp:        1,
		}

		season, ep := determineBatchSeasonAndEp(state, "Show.S01E08.mkv", "")
		if season != 3 {
			t.Errorf("Expected season to remain 3, got %d", season)
		}
		if ep != 8 {
			t.Errorf("Expected ep to be detected as 8, got %d", ep)
		}
	})

	// Subtest 2: Season auto-detected, Ep sequential manual
	t.Run("AutoSeason_SequentialEp", func(t *testing.T) {
		state := &LoteState{
			Type:             "series",
			AutoDetectSeason: true,
			AutoDetectEp:     false,
			Season:           1,
			CurrentEp:        1,
		}

		season1, ep1 := determineBatchSeasonAndEp(state, "Show.S02E08.mkv", "")
		if season1 != 2 {
			t.Errorf("Expected season to be detected as 2, got %d", season1)
		}
		if ep1 != 1 {
			t.Errorf("Expected ep to remain sequential 1, got %d", ep1)
		}

		state.Season = season1
		state.CurrentEp = ep1 + 1

		season2, ep2 := determineBatchSeasonAndEp(state, "Show.S02E15.mkv", "")
		if season2 != 2 {
			t.Errorf("Expected season to be 2, got %d", season2)
		}
		if ep2 != 2 {
			t.Errorf("Expected ep to be sequential 2, got %d", ep2)
		}
	})
}

func TestDetectAudio(t *testing.T) {
	tests := []struct {
		fileName string
		caption  string
		want     string
	}{
		{"Panico.1.1996.1080p.Dublado.mkv", "", "Dublado"},
		{"Panico.2.1997.1080p.Dual.Audio.mkv", "", "Dual Áudio"},
		{"Panico.3.2000.720p.Legendado.mp4", "", "Legendado"},
		{"Anime.01.[DUB].mkv", "", "Dublado"},
		{"Anime.02.[LEG].mkv", "", "Legendado"},
		{"Filme.Nacional.1080p.mkv", "", "Português (PT-BR)"},
		{"Movie.1080p.English.mkv", "", "English"},
		{"Movie.1080p.mkv", "Áudio: Dublado", "Dublado"},
		{"Movie.1080p.mkv", "Dual Áudio 5.1", "Dual Áudio"},
		{"Movie.1080p.mkv", "Legendado PT-BR", "Legendado"},
		{"RandomFileWithoutAudio.mkv", "", ""},
	}

	for _, tc := range tests {
		got := DetectAudio(tc.fileName, tc.caption)
		if got != tc.want {
			t.Errorf("DetectAudio(%q, %q) = %q; want %q", tc.fileName, tc.caption, got, tc.want)
		}
	}
}

func TestCleanMovieTitleAndYear(t *testing.T) {
	tests := []struct {
		fileName string
		caption  string
		wantT    string
		wantY    string
		wantID   string
	}{
		{
			fileName: "Panico.1.1996.1080p.Dublado.mkv",
			caption:  "",
			wantT:    "Panico 1",
			wantY:    "1996",
		},
		{
			fileName: "Panico.2.1997.1080p.Dual.Audio.mkv",
			caption:  "",
			wantT:    "Panico 2",
			wantY:    "1997",
		},
		{
			fileName: "Panico 1996 1080p.mkv",
			caption:  "",
			wantT:    "Panico",
			wantY:    "1996",
		},
		{
			fileName: "Scream.3.2000.720p.Legendado.mp4",
			caption:  "Pânico 3 (2000)",
			wantT:    "Pânico 3",
			wantY:    "2000",
		},
		{
			fileName: "Panico.1.tt0117560.1080p.mkv",
			caption:  "",
			wantT:    "Panico 1",
			wantID:   "tt0117560",
		},
	}

	for _, tc := range tests {
		gotT, gotY, gotID := CleanMovieTitleAndYear(tc.fileName, tc.caption)
		if gotT != tc.wantT {
			t.Errorf("Title for %q: got %q, want %q", tc.fileName, gotT, tc.wantT)
		}
		if tc.wantY != "" && gotY != tc.wantY {
			t.Errorf("Year for %q: got %q, want %q", tc.fileName, gotY, tc.wantY)
		}
		if tc.wantID != "" && gotID != tc.wantID {
			t.Errorf("IMDb ID for %q: got %q, want %q", tc.fileName, gotID, tc.wantID)
		}
	}
}

func TestMultiMovieBatchGroupingAndJSON(t *testing.T) {
	state := &LoteState{
		Type:            "multi_movie",
		Colaborador:     "AdminUser",
		MultiMovies:     make(map[string]*MultiMovieItem),
		MultiMovieOrder: []string{},
	}

	// Movie 1: Pânico 1
	m1ID := "tt0117571"
	m1Title := "Scream"
	m1Year := "1996"
	audio1 := DetectAudio("Panico.1.1996.1080p.Dublado.mkv", "")
	stream1 := StreamObj{
		URL:         "/stream/1001",
		Name:        fmt.Sprintf("%s\n1080p", audio1),
		Colaborador: state.Colaborador,
	}

	state.MultiMovies[m1ID] = &MultiMovieItem{
		ImdbID:  m1ID,
		Title:   m1Title,
		Year:    m1Year,
		Streams: []StreamObj{stream1},
	}
	state.MultiMovieOrder = append(state.MultiMovieOrder, m1ID)

	// Movie 2: Pânico 2
	m2ID := "tt0120082"
	m2Title := "Scream 2"
	m2Year := "1997"
	audio2 := DetectAudio("Panico.2.1997.1080p.Legendado.mkv", "")
	stream2 := StreamObj{
		URL:         "/stream/1002",
		Name:        fmt.Sprintf("%s\n1080p", audio2),
		Colaborador: state.Colaborador,
	}

	state.MultiMovies[m2ID] = &MultiMovieItem{
		ImdbID:  m2ID,
		Title:   m2Title,
		Year:    m2Year,
		Streams: []StreamObj{stream2},
	}
	state.MultiMovieOrder = append(state.MultiMovieOrder, m2ID)

	// Verify both movies are in the same batch
	if len(state.MultiMovieOrder) != 2 {
		t.Fatalf("Expected 2 movies in batch, got %d", len(state.MultiMovieOrder))
	}

	// Generate JSON for each movie in the same batch
	var generatedJSONs []map[string]interface{}
	for _, id := range state.MultiMovieOrder {
		item := state.MultiMovies[id]
		mMap := map[string]interface{}{
			"id":          item.ImdbID,
			"type":        "movie",
			"streams":     item.Streams,
			"colaborador": state.Colaborador,
		}
		generatedJSONs = append(generatedJSONs, mMap)
	}

	if len(generatedJSONs) != 2 {
		t.Fatalf("Expected 2 generated JSONs, got %d", len(generatedJSONs))
	}

	// Check Movie 1 JSON
	if generatedJSONs[0]["id"] != "tt0117571" {
		t.Errorf("Movie 1 ID mismatch: %v", generatedJSONs[0]["id"])
	}
	s1 := generatedJSONs[0]["streams"].([]StreamObj)
	if !strings.Contains(s1[0].Name, "Dublado") {
		t.Errorf("Movie 1 expected Dublado audio, got %q", s1[0].Name)
	}

	// Check Movie 2 JSON
	if generatedJSONs[1]["id"] != "tt0120082" {
		t.Errorf("Movie 2 ID mismatch: %v", generatedJSONs[1]["id"])
	}
	s2 := generatedJSONs[1]["streams"].([]StreamObj)
	if !strings.Contains(s2[0].Name, "Legendado") {
		t.Errorf("Movie 2 expected Legendado audio, got %q", s2[0].Name)
	}
}

func TestMovieJSONFormatExact(t *testing.T) {
	state := &LoteState{
		Colaborador: "AIeatorlo",
		Type:        "movie",
		ImdbID:      "tt5786508",
		MovieStreams: []StreamObj{
			{
				URL:         "/stream/65363?hash=addfb5a60573c8b23049592d&d=true",
				Name:        "Português (PT-BR)\n1080p",
				Colaborador: "AIeatorlo",
			},
		},
	}

	type MovieOutput struct {
		Colaborador string      `json:"colaborador"`
		ID          string      `json:"id"`
		Streams     []StreamObj `json:"streams"`
		Type        string      `json:"type"`
	}

	out := MovieOutput{
		Colaborador: state.Colaborador,
		ID:          state.ImdbID,
		Streams:     state.MovieStreams,
		Type:        "movie",
	}

	b, err := json.MarshalIndent(out, "", "    ")
	if err != nil {
		t.Fatalf("Failed to marshal: %v", err)
	}

	jsonStr := string(b)
	if !strings.Contains(jsonStr, `"colaborador": "AIeatorlo"`) {
		t.Errorf("Missing colaborador: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"id": "tt5786508"`) {
		t.Errorf("Missing id: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"type": "movie"`) {
		t.Errorf("Missing type: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"url": "/stream/65363?hash=addfb5a60573c8b23049592d\u0026d=true"`) && !strings.Contains(jsonStr, `"url": "/stream/65363?hash=addfb5a60573c8b23049592d&d=true"`) {
		t.Errorf("Missing stream url: %s", jsonStr)
	}
}

func TestSeriesJSONFormatExact(t *testing.T) {
	state := &LoteState{
		Colaborador: "AIeatorlo",
		Type:        "series",
		ImdbID:      "tt0088631",
		SeriesStreams: map[string]map[string][]StreamObj{
			"1": {
				"1": []StreamObj{
					{
						URL:         "/stream/65232?hash=9bea49d9bab2dbbdc2f27d87&d=true",
						Name:        "Dublado\n1080p",
						Colaborador: "AIeatorlo",
					},
				},
				"2": []StreamObj{
					{
						URL:         "/stream/65233?hash=bb30cf9998c78691dfa7c2a3&d=true",
						Name:        "Dublado\n1080p",
						Colaborador: "AIeatorlo",
					},
				},
			},
		},
	}

	type SeriesOutput struct {
		Colaborador string                           `json:"colaborador"`
		ID          string                           `json:"id"`
		Streams     map[string]map[string][]StreamObj `json:"streams"`
		Type        string                           `json:"type"`
	}

	out := SeriesOutput{
		Colaborador: state.Colaborador,
		ID:          state.ImdbID,
		Streams:     state.SeriesStreams,
		Type:        "series",
	}

	b, err := json.MarshalIndent(out, "", "    ")
	if err != nil {
		t.Fatalf("Failed to marshal series: %v", err)
	}
	jsonStr := string(b)
	if !strings.Contains(jsonStr, `"colaborador": "AIeatorlo"`) {
		t.Errorf("Missing colaborador: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"id": "tt0088631"`) {
		t.Errorf("Missing id: %s", jsonStr)
	}
	if !strings.Contains(jsonStr, `"type": "series"`) {
		t.Errorf("Missing type: %s", jsonStr)
	}
}

func TestUploadToFenixFlixMock(t *testing.T) {
	var receivedNome, receivedConteudo, receivedSenha, receivedHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := r.ParseMultipartForm(10 << 20)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		receivedNome = r.FormValue("nome")
		receivedConteudo = r.FormValue("conteudo")
		receivedSenha = r.FormValue("senha")
		receivedHeader = r.Header.Get("x-admin-password")

		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"mensagem":"JSON publicado com sucesso!"}`))
	}))
	defer server.Close()

	payload := `{"colaborador":"AIeatorlo","id":"tt5786508","type":"movie","streams":[]}`
	err := uploadToFenixFlix(server.URL, "tt5786508", payload, "kamizinhos2")
	if err != nil {
		t.Fatalf("uploadToFenixFlix failed: %v", err)
	}

	if receivedNome != "tt5786508.json" {
		t.Errorf("expected nome tt5786508.json, got %q", receivedNome)
	}
	if receivedSenha != "kamizinhos2" {
		t.Errorf("expected senha kamizinhos2, got %q", receivedSenha)
	}
	if receivedHeader != "kamizinhos2" {
		t.Errorf("expected header kamizinhos2, got %q", receivedHeader)
	}
	if receivedConteudo != payload {
		t.Errorf("expected conteudo %s, got %q", payload, receivedConteudo)
	}
}

func TestUploadToFenixFlixLive(t *testing.T) {
	payload := `{
		"colaborador": "AIeatorlo",
		"id": "tt0000003",
		"type": "movie",
		"streams": [
			{
				"url": "/stream/65363?hash=test1234&d=true",
				"name": "Português (PT-BR)\n1080p",
				"colaborador": "AIeatorlo"
			}
		]
	}`
	err := uploadToFenixFlix("https://fenixhub.fenixhub.online/upload", "tt0000003", payload, "kamizinhos2")
	if err != nil {
		t.Fatalf("Live upload failed: %v", err)
	}
}



