package autopost

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestCopyMediaUsesTelegramCopyMessage(t *testing.T) {
	originalClient := httpClient
	t.Cleanup(func() { httpClient = originalClient })

	httpClient = &http.Client{Transport: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/bottoken/copyMessage" {
			t.Fatalf("unexpected Telegram endpoint: %s", request.URL.Path)
		}
		if err := request.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if got := request.Form.Get("chat_id"); got != "-1009876543210" {
			t.Fatalf("chat_id = %q", got)
		}
		if got := request.Form.Get("from_chat_id"); got != "-1001234567890" {
			t.Fatalf("from_chat_id = %q", got)
		}
		if got := request.Form.Get("message_id"); got != "42" {
			t.Fatalf("message_id = %q", got)
		}
		if got := request.Form.Get("disable_notification"); got != "true" {
			t.Fatalf("disable_notification = %q", got)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Header:     make(http.Header),
		}, nil
	})}

	if err := CopyMedia("token", "-1009876543210", "-1001234567890", 42, true); err != nil {
		t.Fatal(err)
	}
}

func TestCopyMediaDoesNothingWithoutTarget(t *testing.T) {
	if err := CopyMedia("", "", "-1001234567890", 42, false); err != nil {
		t.Fatal(err)
	}
}

func TestSourceChatID(t *testing.T) {
	chatID, ok := SourceChatID("-1001234567890, -1009876543210", 9876543210)
	if !ok || chatID != "-1009876543210" {
		t.Fatalf("SourceChatID() = %q, %t", chatID, ok)
	}
}

func TestRawChatID(t *testing.T) {
	chatID, err := RawChatID("-1009876543210")
	if err != nil || chatID != 9876543210 {
		t.Fatalf("RawChatID() = %d, %v", chatID, err)
	}
}
