package bot

import (
	"EverythingSuckz/fsb/config"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

func TestGetNextHealthyWorkerSkipsUnhealthy(t *testing.T) {
	origBots := Workers.Bots
	origIndex := Workers.index
	defer func() {
		Workers.Bots = origBots
		Workers.index = origIndex
	}()

	w1 := &Worker{ID: 1, Self: &tg.User{Username: "bot1"}, log: zap.NewNop()}
	w2 := &Worker{ID: 2, Self: &tg.User{Username: "bot2"}, log: zap.NewNop()}
	w3 := &Worker{ID: 3, Self: &tg.User{Username: "bot3"}, log: zap.NewNop()}

	Workers.Init(zap.NewNop())
	Workers.Bots = []*Worker{w1, w2, w3}
	Workers.index = 0

	// Mark worker 2 dead (Token == "" avoids live network reconnect in unit test)
	w2.ReportEngineError(errors.New("rpcDoRequest: engine forcibly closed: context canceled"))
	if w2.IsHealthy() {
		t.Fatal("expected w2 to be marked unhealthy")
	}

	for i := 0; i < 6; i++ {
		picked := GetNextWorker()
		if picked == nil {
			t.Fatal("expected non-nil worker")
		}
		if picked.ID == 2 {
			t.Fatalf("expected unhealthy worker 2 to be skipped on iteration %d", i)
		}
	}

	alt := GetNextHealthyWorker(1)
	if alt == nil || alt.ID != 3 {
		t.Fatalf("expected worker 3 when excluding 1 and 2 is unhealthy, got %+v", alt)
	}

	// Expire unhealthy window and ensure worker 2 re-enters rotation
	w2.MarkUnhealthy(-1 * time.Second)
	if !w2.IsHealthy() {
		t.Fatal("expected w2 to be healthy after window expired")
	}
	seen2 := false
	for i := 0; i < 4; i++ {
		if GetNextWorker().ID == 2 {
			seen2 = true
			break
		}
	}
	if !seen2 {
		t.Fatal("expected recovered worker 2 to re-enter rotation")
	}
}

func TestDCNetworkRespectsForceIPv4(t *testing.T) {
	orig := config.ValueOf.ForceIPv4
	defer func() { config.ValueOf.ForceIPv4 = orig }()

	config.ValueOf.ForceIPv4 = true
	if got := dcNetwork(); got != "tcp4" {
		t.Fatalf("ForceIPv4=true: dcNetwork()=%q, want tcp4", got)
	}
	if NewDCResolver() == nil {
		t.Fatal("expected non-nil resolver")
	}

	config.ValueOf.ForceIPv4 = false
	if got := dcNetwork(); got != "tcp" {
		t.Fatalf("ForceIPv4=false: dcNetwork()=%q, want tcp", got)
	}
}
