package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"EverythingSuckz/fsb/internal/commands"
)

var (
	audioDualRegex      = regexp.MustCompile(`(?i)\b(dual[ -]?áudio|dual[ -]?audio|dual)\b`)
	audioNacionalRegex  = regexp.MustCompile(`(?i)\bnacional\b`)
	audioDubladoRegex   = regexp.MustCompile(`(?i)(\bdublado\b|\bdub\b|#\w*dub\b|🇧🇷)`)
	audioLegendadoRegex = regexp.MustCompile(`(?i)(\blegendado\b|\bleg\b|#\w*leg\b|\bsub(?:bed)?\b|🇺🇸)`)
	titleRegex          = regexp.MustCompile(`(?i)(?:🍿|\bt[ií]tulo:?)\s*\|?\s*([^\n\r]+)`)
	yearRegex           = regexp.MustCompile(`\((\d{4})\)`)
	tagRegex            = regexp.MustCompile(`(#[A-Za-z0-9_]+)`)
	trailingNumRegex    = regexp.MustCompile(`(?i)\s+(?:1|01|I)\s*$`)
)

type ParsedCaption struct {
	Type    string // "Filme" or "Série"
	Title   string
	Season  int
	Episode int
	Audio   string
	Year    int
	Tag     string
}

type CinemetaMeta struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ReleaseInfo string `json:"releaseInfo"`
}

type CinemetaResponse struct {
	Metas []CinemetaMeta `json:"metas"`
}

func DetectAudio(fileName, caption string) string {
	combined := fileName + "\n" + caption
	if audioDualRegex.MatchString(combined) {
		return "Dual Áudio"
	}

	for _, line := range strings.Split(caption, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "▶️") || strings.HasPrefix(trimmed, "🔊") || strings.HasPrefix(trimmed, "Áudio:") || strings.HasPrefix(trimmed, "Audio:") {
			if audioDubladoRegex.MatchString(trimmed) {
				return "Dublado"
			}
			if audioLegendadoRegex.MatchString(trimmed) {
				return "Legendado"
			}
		}
	}

	if audioDubladoRegex.MatchString(combined) {
		return "Dublado"
	}
	if audioLegendadoRegex.MatchString(combined) {
		return "Legendado"
	}
	if audioNacionalRegex.MatchString(combined) {
		return "Nacional"
	}
	return "Desconhecido"
}

func ParseCaption(fileName, caption string) ParsedCaption {
	res := ParsedCaption{}

	// Audio
	res.Audio = DetectAudio(fileName, caption)

	// Season & Episode using existing bot detection logic
	season, ep, _ := commands.DetectSeasonAndEpisode(fileName, caption)
	if season == 0 || ep == 0 {
		// Fallback for tags like #T13E02dub or #S13E02leg
		tagSeRegex := regexp.MustCompile(`(?i)(?:^|[^a-zA-Z0-9])[ST](\d{1,2})(?:E|EP)(\d{1,3})`)
		if m := tagSeRegex.FindStringSubmatch(caption); len(m) > 2 {
			if s, err := strconv.Atoi(m[1]); err == nil && s > 0 {
				season = s
			}
			if e, err := strconv.Atoi(m[2]); err == nil && e > 0 {
				ep = e
			}
		}
	}
	res.Season = season
	res.Episode = ep

	if season > 0 || ep > 0 {
		res.Type = "Série"
	} else {
		res.Type = "Filme"
	}

	// Title from 🍿
	if m := titleRegex.FindStringSubmatch(caption); len(m) > 1 {
		res.Title = strings.TrimSpace(m[1])
	}

	// Year (e.g. (2026))
	if m := yearRegex.FindStringSubmatch(caption); len(m) > 1 {
		if y, err := strconv.Atoi(m[1]); err == nil {
			res.Year = y
		}
	}

	// Tag (e.g. #T13E02dub)
	if m := tagRegex.FindStringSubmatch(caption); len(m) > 1 {
		res.Tag = m[1]
	}

	return res
}

func SearchCinemetaMovie(title string, year int) (*CinemetaMeta, error) {
	client := &http.Client{Timeout: 6 * time.Second}

	queries := []string{title}
	clean := title
	// Se o título termina com " 1" ou " 01", tenta também sem o número (ex: "Pânico 1" -> "Pânico")
	if trailingNumRegex.MatchString(title) {
		clean = strings.TrimSpace(trailingNumRegex.ReplaceAllString(title, ""))
		queries = append(queries, clean)
	}

	// Variação sem acento (ex: Pânico -> Panico)
	unaccent := strings.NewReplacer("â", "a", "á", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c").Replace(clean)
	if unaccent != clean {
		queries = append(queries, unaccent)
	}

	var bestFallback *CinemetaMeta
	for _, q := range queries {
		apiURL := fmt.Sprintf("https://v3-cinemeta.strem.io/catalog/movie/top/search=%s.json", url.PathEscape(q))
		req, err := http.NewRequest("GET", apiURL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var result CinemetaResponse
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil || len(result.Metas) == 0 {
			continue
		}

		// Se tiver ano, procura correspondência exata de ano
		if year > 0 {
			yearStr := strconv.Itoa(year)
			for i := range result.Metas {
				if result.Metas[i].ReleaseInfo == yearStr {
					matched := result.Metas[i]
					return &matched, nil
				}
			}
		}

		// Guarda o primeiro resultado como fallback caso nenhuma query bata o ano
		if bestFallback == nil && len(result.Metas) > 0 {
			fallback := result.Metas[0]
			bestFallback = &fallback
		}
	}

	if bestFallback != nil {
		return bestFallback, nil
	}

	return nil, fmt.Errorf("nenhum resultado encontrado no Cinemeta")
}

func GenerateMovieJSON(meta *CinemetaMeta, audio, quality, streamURL, colaborador string) (string, error) {
	streamName := fmt.Sprintf("%s\n%s", audio, quality)
	finalJSONMap := map[string]interface{}{
		"id":   meta.ID,
		"type": "movie",
		"streams": []map[string]string{
			{
				"url":         streamURL,
				"name":        streamName,
				"colaborador": colaborador,
			},
		},
		"colaborador": colaborador,
	}

	b, err := json.MarshalIndent(finalJSONMap, "", "    ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func printResult(p ParsedCaption) {
	fmt.Printf("  📁 Tipo:       %s\n", p.Type)
	fmt.Printf("  🍿 Título:     %s\n", p.Title)
	if p.Type == "Série" {
		fmt.Printf("  📺 Temporada:  %d\n", p.Season)
		fmt.Printf("  🔢 Episódio:   %d\n", p.Episode)
	}
	fmt.Printf("  🔊 Áudio:      %s\n", p.Audio)
	if p.Year > 0 {
		fmt.Printf("  📅 Ano:        %d\n", p.Year)
	}
	if p.Tag != "" {
		fmt.Printf("  🏷️  Hashtag:    %s\n", p.Tag)
	}
}

func main() {
	fmt.Println("==================================================")
	fmt.Println("  TESTADOR DE PARSER / FRANQUIAS (FORA DO BOT) ")
	fmt.Println("==================================================")

	sampleSerieDub := `🍿 | American Horror Story
📺 | Temporada 13 - Episódio 02
▶️ | Dublado 🇧🇷 (2026)
#T13E02dub`

	sampleSerieLeg := `🍿 | American Horror Story
📺 | Temporada 13 - Episódio 01
▶️ | Legendado 🇺🇸 (2026)
#T13E01leg`

	testSamples := []struct {
		name    string
		caption string
	}{
		{"Série - Dublado", sampleSerieDub},
		{"Série - Legendado", sampleSerieLeg},
	}

	for _, s := range testSamples {
		p := ParseCaption("", s.caption)
		fmt.Printf("\n--- [%s] ---\n", s.name)
		fmt.Println(">> Metadados:")
		printResult(p)
	}

	// Demonstração de FRANQUIA AUTOMÁTICA (Ex: Pânico 1 e Pânico 2)
	fmt.Println("\n==================================================")
	fmt.Println("🎬 TESTE DE FRANQUIA: PÂNICO 1 & PÂNICO 2")
	fmt.Println("==================================================")

	franquiaFilmes := []struct {
		rotulo    string
		caption   string
		streamURL string
	}{
		{
			rotulo: "Arquivo 1 (Pânico 1)",
			caption: `🍿 | Pânico 1
▶️ | Dublado 🇧🇷 (1996)
#filme #panico1`,
			streamURL: "https://meubot.com/stream/panico_1.mkv",
		},
		{
			rotulo: "Arquivo 2 (Pânico 2)",
			caption: `🍿 | Pânico 2
▶️ | Dublado 🇧🇷 (1997)
#filme #panico2`,
			streamURL: "https://meubot.com/stream/panico_2.mkv",
		},
	}

	for _, item := range franquiaFilmes {
		p := ParseCaption("", item.caption)
		fmt.Printf("\n>>> Processando %s:\n", item.rotulo)
		printResult(p)

		meta, err := SearchCinemetaMovie(p.Title, p.Year)
		if err != nil {
			fmt.Printf("  ❌ Erro Cinemeta: %v\n", err)
			continue
		}

		fmt.Printf("  🔍 Cinemeta: %s (%s) -> IMDb ID: %s\n", meta.Name, meta.ReleaseInfo, meta.ID)
		jsonOut, err := GenerateMovieJSON(meta, p.Audio, "1080p", item.streamURL, "Colaborador")
		if err != nil {
			fmt.Printf("  ❌ Erro JSON: %v\n", err)
			continue
		}

		fmt.Printf("  📄 JSON Gerado (%s.json):\n", meta.ID)
		fmt.Println(jsonOut)
	}

	// Se houver argumento
	if len(os.Args) > 1 {
		if os.Args[1] == "-i" || os.Args[1] == "--interactive" {
			fmt.Println("\n==================================================")
			fmt.Println("Modo interativo. Cole sua legenda abaixo.")
			fmt.Println("Pressione ENTER duas vezes seguidas para processar (ou Ctrl+C para sair):")
			fmt.Println("==================================================")

			scanner := bufio.NewScanner(os.Stdin)
			var lines []string
			for scanner.Scan() {
				line := scanner.Text()
				if line == "" && len(lines) > 0 {
					fullText := strings.Join(lines, "\n")
					p := ParseCaption("", fullText)
					fmt.Println("\n>> Resultado detectado:")
					printResult(p)
					fmt.Println("\nDigite outra legenda (ENTER duplo para finalizar):")
					lines = nil
					continue
				}
				lines = append(lines, line)
			}
			return
		}

		custom := strings.Join(os.Args[1:], " ")
		p := ParseCaption("", custom)
		fmt.Println("\n--- [Texto passado via argumento] ---")
		printResult(p)
		return
	}

	fmt.Println("\n==================================================")
	fmt.Println("Dica: Use `go run cmd/test_caption/main.go --interactive` para testar textos.")
	fmt.Println("Ou passe a legenda entre aspas como argumento.")
	fmt.Println("==================================================")
}
