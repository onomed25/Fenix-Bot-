package main

import (
	"EverythingSuckz/fsb/config"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"runtime"

	"github.com/spf13/cobra"
)

const versionString = "3.2.0"

var rootCmd = &cobra.Command{
	Use:               "fsb [command]",
	Short:             "Telegram File Stream Bot",
	Long:              "Telegram Bot to generate direct streamable links for telegram media.",
	Example:           "fsb run --port 8080",
	Version:           versionString,
	CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	Run:               runApp,
}

func init() {
	// Disable HTTP/2 globally to prevent http2configureTransports segfault
	// on AMD EPYC 256-CPU hosts (Shard Cloud / Square Cloud).
	http.DefaultTransport = &http.Transport{
		DisableKeepAlives: false,
		TLSNextProto:      make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
		TLSClientConfig:   &tls.Config{},
	}

	if runtime.NumCPU() > 4 {
		runtime.GOMAXPROCS(2)
	}
	config.SetFlagsFromConfig(runCmd)
	config.SetFlagsFromConfig(rootCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(sessionCmd)
	rootCmd.SetVersionTemplate(fmt.Sprintf(`Telegram File Stream Bot version %s`, versionString))
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
