package bot

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/commands"
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/celestix/gotgproto"
	"github.com/celestix/gotgproto/sessionMaker"
	"github.com/gotd/td/clock"
	"github.com/gotd/td/telegram/dcs"
)

func dcNetwork() string {
	if config.ValueOf.ForceIPv4 {
		return "tcp4"
	}
	return "tcp"
}

// NewDCResolver returns a Telegram DC resolver with TCP keepalives and
// IPv4-only dialing when FORCE_IPV4 is enabled (default true), avoiding
// broken IPv6 tunnels on container hosts like Koyeb.
func NewDCResolver() dcs.Resolver {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 20 * time.Second,
	}
	return dcs.Plain(dcs.PlainOptions{
		Network: dcNetwork(),
		Dial:    dialer.DialContext,
	})
}

func buildGotgLogger(log *zap.Logger) *zap.Logger {
	if log == nil {
		return zap.NewNop()
	}
	gotgLogger := log.Named("gotgproto")
	if !config.ValueOf.Dev {
		gotgLogger = gotgLogger.WithOptions(zap.IncreaseLevel(zapcore.WarnLevel))
	}
	return gotgLogger
}

var origSystemClock = clock.System

type offsetClock struct {
	offset time.Duration
}

func (o *offsetClock) Ticker(d time.Duration) clock.Ticker {
	return origSystemClock.Ticker(d)
}

func (o *offsetClock) Timer(d time.Duration) clock.Timer {
	return origSystemClock.Timer(d)
}

func (o *offsetClock) Now() time.Time {
	return time.Now().Add(o.offset)
}

func SyncTime(log *zap.Logger) {
	defer func() {
		if r := recover(); r != nil {
			log.Warn("Clock sync recovered from panic", zap.Any("panic", r))
		}
	}()

	hosts := []string{"api.telegram.org", "www.google.com"}
	for _, host := range hosts {
		conn, err := tls.DialWithDialer(
			&net.Dialer{Timeout: 5 * time.Second},
			dcNetwork(),
			host+":443",
			&tls.Config{ServerName: host},
		)
		if err != nil {
			log.Warn("Clock sync dial failed", zap.String("host", host), zap.Error(err))
			continue
		}

		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		start := time.Now()
		if _, err := fmt.Fprintf(conn, "HEAD / HTTP/1.0\r\nHost: %s\r\nConnection: close\r\n\r\n", host); err != nil {
			conn.Close()
			log.Warn("Clock sync write failed", zap.String("host", host), zap.Error(err))
			continue
		}

		scanner := bufio.NewScanner(conn)
		found := false
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "date:") {
				dateStr := strings.TrimSpace(line[5:])
				serverTime, err := http.ParseTime(dateStr)
				if err != nil {
					log.Warn("Clock sync: invalid Date header", zap.String("host", host), zap.String("date", dateStr))
					break
				}

				rtt := time.Since(start)
				offset := serverTime.Add(rtt / 2).Sub(time.Now())
				log.Info("Clock sync", zap.String("source", host), zap.Duration("offset", offset))
				if offset > time.Second || offset < -time.Second {
					clock.System = &offsetClock{offset: offset}
					log.Info("MTProto clock adjusted", zap.Duration("offset", offset))
				}
				found = true
				break
			}
		}
		conn.Close()
		if found {
			return
		}
	}
	log.Warn("Clock sync failed: no time source reachable")
}

var Bot *gotgproto.Client

func StartClient(log *zap.Logger) (*gotgproto.Client, error) {
	SyncTime(log)

	const maxRetries = 5
	for attempt := 1; attempt <= maxRetries; attempt++ {
		client, err := startClientOnce(log)
		if err == nil {
			Bot = client
			return client, nil
		}
		log.Warn("StartClient failed, will retry",
			zap.Int("attempt", attempt),
			zap.Int("maxRetries", maxRetries),
			zap.Error(err),
		)
		if strings.Contains(err.Error(), "AUTH_KEY_DUPLICATED") || strings.Contains(err.Error(), "406") {
			time.Sleep(time.Duration(attempt*6) * time.Second)
		} else {
			time.Sleep(time.Duration(attempt*3) * time.Second)
		}
		if attempt >= 2 {
			log.Info("Removing potentially stale session file for fresh auth")
			_ = os.Remove("fsb.session")
			_ = os.Remove("gotgproto_simple.session")
		}
	}
	return nil, fmt.Errorf("StartClient: failed after %d retries", maxRetries)
}

func startClientOnce(log *zap.Logger) (*gotgproto.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resultChan := make(chan struct {
		client *gotgproto.Client
		err    error
	}, 1)
	go func() {
		// Clean up any stale sessions left over on disk in the container
		_ = os.Remove("fsb.session")
		_ = os.Remove("gotgproto_simple.session")
		_ = os.RemoveAll("sessions")

		log.Info("Starting bot with fresh in-memory session")
		gotgLogger := buildGotgLogger(log)
		client, err := gotgproto.NewClient(
			int(config.ValueOf.ApiID),
			config.ValueOf.ApiHash,
			gotgproto.ClientTypeBot(config.ValueOf.BotToken),
			&gotgproto.ClientOpts{
				Session:           sessionMaker.SimpleSession(),
				InMemory:          true,
				DisableCopyright:  true,
				Logger:            gotgLogger,
				Resolver:          NewDCResolver(),
				NoUpdates:         config.ValueOf.StreamOnly,
				CompressThreshold: -1,
				Middlewares:       GetFloodWaitOnlyMiddleware(log),
			},
		)
		resultChan <- struct {
			client *gotgproto.Client
			err    error
		}{client, err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-resultChan:
		if result.err != nil {
			return nil, result.err
		}
		if !config.ValueOf.StreamOnly {
			commands.Load(log, result.client.Dispatcher)
		} else {
			log.Info("Running in StreamOnly mode. Message handlers are disabled.")
		}
		log.Info("Client started", zap.String("username", result.client.Self.Username))
		return result.client, nil
	}
}

