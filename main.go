package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
)

const (
	maxQuickFailures = 10
	quickFailWindow  = 60 * time.Second
	restartDelay     = 6 * time.Second
)

func main() {
	runtime.GOMAXPROCS(1)
	debug.SetGCPercent(50)

	fmt.Printf("[wrapper] Starting Fenix Bot supervisor (go=%s cpus=%d PORT=%q HOST=%q)...\n",
		runtime.Version(), runtime.NumCPU(), os.Getenv("PORT"), os.Getenv("HOST"))

	binPath := "./fsb"
	if fi, err := os.Stat(binPath); err != nil || fi.IsDir() {
		fmt.Printf("[wrapper] %s binary not found, building from ./cmd/fsb...\n", binPath)
		bCmd := exec.Command("go", "build", "-o", "fsb", "-ldflags=-w -s", "./cmd/fsb")
		bCmd.Stdout = os.Stdout
		bCmd.Stderr = os.Stderr
		if err := bCmd.Run(); err != nil {
			fmt.Printf("[wrapper] FATAL: failed to compile %s: %v\n", binPath, err)
			os.Exit(1)
		}
	}
	if err := os.Chmod(binPath, 0755); err != nil {
		fmt.Printf("[wrapper] Warning: chmod %s: %v\n", binPath, err)
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	quickFailures := 0
	for {
		cmd := exec.Command(binPath, "run")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		cmd.Env = append(os.Environ(),
			"GOMAXPROCS=2",
			"GOMEMLIMIT=400MiB",
			"GODEBUG=asyncpreemptoff=1,madvdontneed=1,http2client=0,cpu.aes=off,cpu.avx=off",
			"GOTRACEBACK=all",
		)

		started := time.Now()
		if err := cmd.Start(); err != nil {
			fmt.Printf("[wrapper] Failed to start bot: %v\n", err)
			os.Exit(1)
		}

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		var err error
	wait:
		for {
			select {
			case s := <-sigs:
				if cmd.Process != nil {
					_ = cmd.Process.Signal(s)
				}
			case err = <-done:
				break wait
			}
		}

		if err == nil {
			fmt.Printf("[wrapper] Bot exited cleanly\n")
			return
		}

		if time.Since(started) < quickFailWindow {
			quickFailures++
		} else {
			quickFailures = 1
		}
		fmt.Printf("[wrapper] Bot exited after %s: %v (failure %d/%d)\n",
			time.Since(started).Round(time.Second), err, quickFailures, maxQuickFailures)
		if quickFailures >= maxQuickFailures {
			fmt.Printf("[wrapper] Too many failures, exiting\n")
			os.Exit(1)
		}

		select {
		case s := <-sigs:
			fmt.Printf("[wrapper] Received %v, exiting\n", s)
			return
		case <-time.After(restartDelay):
		}
	}
}
