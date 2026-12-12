package main

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/cache"
	"EverythingSuckz/fsb/internal/routes"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

var runCmd = &cobra.Command{
	Use:                "run",
	Short:              "Run the bot with the given configuration.",
	DisableSuggestions: false,
	Run:                runApp,
}

var startTime time.Time = time.Now()

func runApp(cmd *cobra.Command, args []string) {
	// initialize logger early so config loading is logged to file
	utils.InitLogger(false)
	config.Load(utils.Logger, cmd)
	// reinitialize with correct dev mode
	utils.InitLogger(config.ValueOf.Dev)
	log := utils.Logger
	mainLogger := log.Named("Main")
	mainLogger.Info("Starting server")
	router := getRouter(log)

	if config.ValueOf.Dev {
		router.Use(func(c *gin.Context) {
			mainLogger.Info("HTTP",
				zap.String("method", c.Request.Method),
				zap.String("path", c.Request.URL.Path),
				zap.String("remote", c.Request.RemoteAddr),
			)
			c.Next()
		})
	}

	mainLogger.Info("File Stream Bot", zap.String("version", versionString))
	mainLogger.Sugar().Infof("Server is running at %s", config.ValueOf.Host)

	listenAddr := ":80"
	if config.ValueOf.Port > 0 {
		listenAddr = fmt.Sprintf(":%d", config.ValueOf.Port)
	}

	if config.ValueOf.UserbotOnly {
		if config.ValueOf.UserSession == "" {
			mainLogger.Fatal("USERBOT_ONLY requires USER_SESSION")
		}
		cache.InitCache(log)
		bot.StartUserBot(log)
		mainLogger.Info("Userbot-only monitor started", zap.String("addr", listenAddr))
		if err := router.Run(listenAddr); err != nil && err != http.ErrServerClosed {
			mainLogger.Fatal("HTTP server failed", zap.String("addr", listenAddr), zap.Error(err))
		}
		return
	}

	mainBot, err := bot.StartClient(log)
	if err != nil {
		log.Sugar().Fatalf("Failed to start main bot: %v", err)
	}
	cache.InitCache(log)
	workers, err := bot.StartWorkers(log)
	if err != nil {
		log.Sugar().Fatalf("Failed to start workers: %v", err)
	}
	workers.AddDefaultClient(mainBot, mainBot.Self)
	bot.StartUserBot(log)
	mainLogger.Info("All bot workers and services successfully started")

	mainLogger.Info("HTTP server listening", zap.String("addr", listenAddr))
	if err := router.Run(listenAddr); err != nil && err != http.ErrServerClosed {
		mainLogger.Fatal("HTTP server failed", zap.String("addr", listenAddr), zap.Error(err))
	}
}

func getRouter(log *zap.Logger) *gin.Engine {
	var router *gin.Engine
	if config.ValueOf.Dev {
		gin.SetMode(gin.DebugMode)
		router = gin.Default()
		router.Use(gin.ErrorLogger())
	} else {
		gin.SetMode(gin.ReleaseMode)
		router = gin.New()
		router.Use(gin.Recovery())
	}
	rootHandler := func(ctx *gin.Context) {
		ctx.JSON(http.StatusOK, types.RootResponse{
			Message: "Server is running.",
			Ok:      true,
			Uptime:  utils.TimeFormat(uint64(time.Since(startTime).Seconds())),
			Version: versionString,
		})
	}
	router.GET("/", rootHandler)
	router.HEAD("/", rootHandler)
	routes.Load(log, router)
	return router
}
