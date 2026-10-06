package main

import (
	"os"
	"os/exec"
)

func main() {
	// If precompiled binary 'fsb' exists, ensure it is executable and run it
	if fi, err := os.Stat("./fsb"); err == nil && !fi.IsDir() {
		_ = os.Chmod("./fsb", 0755)
		cmd := exec.Command("./fsb", "run")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		if err := cmd.Run(); err != nil {
			os.Exit(1)
		}
		return
	}

	// Fallback: run via go run ./cmd/fsb run
	cmd := exec.Command("go", "run", "./cmd/fsb", "run")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
}
