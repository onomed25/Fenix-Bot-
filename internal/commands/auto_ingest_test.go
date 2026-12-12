package commands

import "testing"

func TestExtractAutoTitleFromFenixCaption(t *testing.T) {
	caption := "**Temporada**: 6\n**Título IMDb**: The Desert-Born Outlaws\n**Áudio**: Dublado"
	title, year := extractAutoTitle("arquivo.mkv", caption)
	if title != "The Desert-Born Outlaws" {
		t.Fatalf("title = %q, want %q", title, "The Desert-Born Outlaws")
	}
	if year != "" {
		t.Fatalf("year = %q, want empty", year)
	}
}

func TestExtractAutoTitleFromFileName(t *testing.T) {
	title, year := extractAutoTitle("Nightcrawler.2014.1080p.WEB-DL.Dublado.mkv", "")
	if title != "Nightcrawler" {
		t.Fatalf("title = %q, want %q", title, "Nightcrawler")
	}
	if year != "2014" {
		t.Fatalf("year = %q, want %q", year, "2014")
	}
}

func TestDetectAutoAudio(t *testing.T) {
	tests := map[string]string{
		"Movie.1080p.Dublado.mkv":      "Dublado",
		"Movie.Dual Audio.720p.mkv":    "Dual Áudio",
		"Movie.1080p.Legendado.mkv":    "Legendado",
		"Movie.1080p.unknown.mkv":      "Áudio não informado",
		"Movie.1080p.PT-BR.WEB-DL.mkv": "Dublado",
	}
	for input, want := range tests {
		if got := detectAutoAudio(input); got != want {
			t.Errorf("detectAutoAudio(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsPublicStreamHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"https://stream.example.com", true},
		{"https://fenixhub.fenixhub.online", true},
		{"http://192.168.1.10:8080", false},
		{"http://localhost:8080", false},
		{"not a URL", false},
	}
	for _, tt := range tests {
		if got := isPublicStreamHost(tt.host); got != tt.want {
			t.Errorf("isPublicStreamHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
}

func TestWithQueryValue(t *testing.T) {
	got := withQueryValue("https://example.com/upload?existing=yes", "force_pendente", "true")
	want := "https://example.com/upload?existing=yes&force_pendente=true"
	if got != want {
		t.Fatalf("withQueryValue() = %q, want %q", got, want)
	}
}
