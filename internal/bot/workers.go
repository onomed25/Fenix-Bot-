package bot

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/commands"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/celestix/gotgproto/sessionMaker"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

type Worker struct {
	ID               int
	Client           *gotgproto.Client
	Self             *tg.User
	Token            string
	IsDefault        bool
	log              *zap.Logger
	clientPtr        atomic.Pointer[gotgproto.Client]
	unhealthyUntilNs atomic.Int64
	lastReconnectNs  atomic.Int64
	reconnecting     atomic.Bool
}

func (w *Worker) String() string {
	return fmt.Sprintf("{Worker (%d|@%s)}", w.ID, w.Self.Username)
}

func (w *Worker) GetClient() *gotgproto.Client {
	if c := w.clientPtr.Load(); c != nil {
		return c
	}
	return w.Client
}

func (w *Worker) setClient(c *gotgproto.Client) {
	w.clientPtr.Store(c)
}

func (w *Worker) IsHealthy() bool {
	until := w.unhealthyUntilNs.Load()
	if until == 0 {
		return true
	}
	return time.Now().UnixNano() >= until
}

// MarkUnhealthy marks the worker unhealthy for the given duration without
// triggering network calls (also useful in unit tests).
func (w *Worker) MarkUnhealthy(d time.Duration) {
	w.unhealthyUntilNs.Store(time.Now().Add(d).UnixNano())
}

// ReportEngineError marks this worker temporarily unhealthy so incoming stream
// requests fail over immediately, and reconnects its MTProto client in the background.
func (w *Worker) ReportEngineError(cause error) {
	w.MarkUnhealthy(30 * time.Second)
	if w.Token == "" {
		return
	}
	if !w.reconnecting.CompareAndSwap(false, true) {
		return
	}
	go w.reconnect(cause)
}

func (w *Worker) reconnect(cause error) {
	defer w.reconnecting.Store(false)

	logger := w.log
	if logger == nil {
		logger = zap.NewNop()
	}

	const minCooldown = 5 * time.Second
	if last := w.lastReconnectNs.Load(); last > 0 {
		elapsed := time.Since(time.Unix(0, last))
		if elapsed < minCooldown {
			time.Sleep(minCooldown - elapsed)
		}
	}
	w.lastReconnectNs.Store(time.Now().UnixNano())

	username := ""
	if w.Self != nil {
		username = w.Self.Username
	}
	logger.Warn("Worker MTProto engine closed; reconnecting in background",
		zap.Int("workerID", w.ID),
		zap.String("username", username),
		zap.Error(cause),
	)

	if oldClient := w.GetClient(); oldClient != nil {
		oldClient.Stop()
	}

	newClient, err := startWorkerWithTimeout(logger, w.Token, w.ID, w.IsDefault, 35*time.Second)
	if err != nil {
		logger.Error("Worker background reconnect failed",
			zap.Int("workerID", w.ID),
			zap.String("username", username),
			zap.Error(err),
		)
		w.MarkUnhealthy(15 * time.Second)
		return
	}

	w.setClient(newClient)
	w.unhealthyUntilNs.Store(0)
	logger.Info("Worker recovered with fresh MTProto session",
		zap.Int("workerID", w.ID),
		zap.String("username", newClient.Self.Username),
	)
}

type BotWorkers struct {
	Bots     []*Worker
	starting int
	index    int
	mut      sync.Mutex
	log      *zap.Logger
}

var Workers *BotWorkers = &BotWorkers{
	log:  nil,
	Bots: make([]*Worker, 0),
}

func (w *BotWorkers) Init(log *zap.Logger) {
	w.log = log.Named("Workers")
}

func (w *BotWorkers) AddDefaultClient(client *gotgproto.Client, self *tg.User) {
	w.mut.Lock()
	defer w.mut.Unlock()
	if w.Bots == nil {
		w.Bots = make([]*Worker, 0)
	}
	w.starting++
	worker := &Worker{
		Client:    client,
		ID:        w.starting,
		Self:      self,
		Token:     config.ValueOf.BotToken,
		IsDefault: true,
		log:       w.log,
	}
	worker.setClient(client)
	w.Bots = append(w.Bots, worker)
	w.log.Sugar().Info("Default bot loaded")
}

func (w *BotWorkers) incStarting() int {
	w.mut.Lock()
	defer w.mut.Unlock()
	w.starting++
	return w.starting
}

func (w *BotWorkers) Add(token string) (err error) {
	botID := w.incStarting()
	client, err := startWorker(w.log, token, botID)
	if err != nil {
		return err
	}
	w.log.Sugar().Infof("Bot @%s loaded with ID %d", client.Self.Username, botID)

	w.mut.Lock()
	worker := &Worker{
		Client: client,
		ID:     botID,
		Self:   client.Self,
		Token:  token,
		log:    w.log,
	}
	worker.setClient(client)
	w.Bots = append(w.Bots, worker)
	w.mut.Unlock()
	return nil
}

func GetNextWorker() *Worker {
	return GetNextHealthyWorker(0)
}

func GetNextHealthyWorker(excludeID int) *Worker {
	Workers.mut.Lock()
	defer Workers.mut.Unlock()
	n := len(Workers.Bots)
	if n == 0 {
		return nil
	}

	// Pass 1: prefer healthy worker other than excludeID.
	for step := 1; step <= n; step++ {
		idx := (Workers.index + step) % n
		cand := Workers.Bots[idx]
		if cand.ID != excludeID && cand.IsHealthy() {
			Workers.index = idx
			if Workers.log != nil {
				Workers.log.Sugar().Debugf("Using worker %d", cand.ID)
			}
			return cand
		}
	}

	// Pass 2: any worker other than excludeID.
	for step := 1; step <= n; step++ {
		idx := (Workers.index + step) % n
		cand := Workers.Bots[idx]
		if cand.ID != excludeID {
			Workers.index = idx
			return cand
		}
	}

	// Pass 3: single-worker fallback.
	Workers.index = (Workers.index + 1) % n
	return Workers.Bots[Workers.index]
}

func StartWorkers(log *zap.Logger) (*BotWorkers, error) {
	Workers.Init(log)

	if len(config.ValueOf.MultiTokens) == 0 {
		Workers.log.Sugar().Info("No worker bot tokens provided, skipping worker initialization")
		return Workers, nil
	}
	_ = os.RemoveAll("sessions")
	Workers.log.Sugar().Info("Starting workers with in-memory sessions")

	var wg sync.WaitGroup
	var successfulStarts int32
	totalBots := len(config.ValueOf.MultiTokens)

	for i := 0; i < totalBots; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				err := Workers.Add(config.ValueOf.MultiTokens[i])
				done <- err
			}()

			select {
			case err := <-done:
				if err != nil {
					Workers.log.Error("Failed to start worker", zap.Int("index", i), zap.Error(err))
				} else {
					atomic.AddInt32(&successfulStarts, 1)
				}
			case <-ctx.Done():
				Workers.log.Error("Timed out starting worker", zap.Int("index", i))
			}
		}(i)
	}

	wg.Wait() // Wait for all goroutines to finish
	Workers.log.Sugar().Infof("Successfully started %d/%d bots", successfulStarts, totalBots)
	return Workers, nil
}

func startWorker(l *zap.Logger, botToken string, index int) (*gotgproto.Client, error) {
	return startWorkerSession(l, botToken, index, false)
}

func startWorkerWithTimeout(l *zap.Logger, botToken string, index int, isDefault bool, timeout time.Duration) (*gotgproto.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	type res struct {
		client *gotgproto.Client
		err    error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := startWorkerSession(l, botToken, index, isDefault)
		ch <- res{client: c, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.client, r.err
	}
}

func startWorkerSession(l *zap.Logger, botToken string, index int, isDefault bool) (*gotgproto.Client, error) {
	if l == nil {
		l = zap.NewNop()
	}
	log := l.Named("Worker").Sugar()
	gotgLogger := buildGotgLogger(l)
	noUpdates := !isDefault || config.ValueOf.StreamOnly

	for attempt := 1; attempt <= 3; attempt++ {
		client, err := gotgproto.NewClient(
			int(config.ValueOf.ApiID),
			config.ValueOf.ApiHash,
			gotgproto.ClientTypeBot(botToken),
			&gotgproto.ClientOpts{
				Session:           sessionMaker.SimpleSession(),
				InMemory:          true,
				DisableCopyright:  true,
				Logger:            gotgLogger,
				Resolver:          NewDCResolver(),
				NoUpdates:         noUpdates,
				CompressThreshold: -1,
				Middlewares:       GetFloodWaitOnlyMiddleware(l),
			},
		)
		if err == nil {
			if isDefault && !config.ValueOf.StreamOnly {
				commands.Load(l, client.Dispatcher)
			}
			return client, nil
		}
		log.Warnf("Worker %d: start failed on attempt %d/3: %v", index, attempt, err)
		if strings.Contains(err.Error(), "AUTH_KEY_DUPLICATED") || strings.Contains(err.Error(), "406") {
			time.Sleep(time.Duration(attempt*5) * time.Second)
		} else {
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}
	}
	return nil, fmt.Errorf("worker %d: failed after retries", index)
}
