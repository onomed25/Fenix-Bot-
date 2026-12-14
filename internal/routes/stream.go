package routes

import (
	"EverythingSuckz/fsb/internal/bot"
	"EverythingSuckz/fsb/internal/stream"
	"EverythingSuckz/fsb/internal/types"
	"EverythingSuckz/fsb/internal/utils"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/celestix/gotgproto"
	"github.com/gotd/td/tg"
	range_parser "github.com/quantumsheep/range-parser"
	"go.uber.org/zap"

	"github.com/gin-gonic/gin"
)

var log *zap.Logger

func (e *allRoutes) LoadHome(r *Route) {
	log = e.log.Named("Stream")
	defer log.Info("Loaded stream route")
	r.Engine.GET("/stream/:messageID", getStreamRoute)
	r.Engine.HEAD("/stream/:messageID", getStreamRoute)
}

func getStreamRoute(ctx *gin.Context) {
	w := ctx.Writer
	r := ctx.Request

	messageIDParm := ctx.Param("messageID")
	messageID, err := strconv.Atoi(messageIDParm)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	authHash := ctx.Query("hash")
	if authHash == "" {
		http.Error(w, "missing hash param", http.StatusBadRequest)
		return
	}

	worker := bot.GetNextWorker()
	if worker == nil {
		http.Error(w, "Bot is starting up, please retry shortly", http.StatusServiceUnavailable)
		return
	}
	client := worker.GetClient()

	file, err := utils.TimeFuncWithResult(log, "FileFromMessage", func() (*types.File, error) {
		return utils.FileFromMessage(ctx, client, messageID)
	})
	if err != nil && r.Context().Err() == nil && utils.IsDeadEngineError(err) {
		worker.ReportEngineError(err)
		if alt := bot.GetNextHealthyWorker(worker.ID); alt != nil && alt.ID != worker.ID {
			worker = alt
			client = worker.GetClient()
			file, err = utils.TimeFuncWithResult(log, "FileFromMessage", func() (*types.File, error) {
				return utils.FileFromMessage(ctx, client, messageID)
			})
		}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	expectedHash := file.EnsureHash()
	if !utils.CheckHash(authHash, expectedHash) {
		http.Error(w, "invalid hash", http.StatusBadRequest)
		return
	}

	// for photo messages
	if file.FileSize == 0 {
		res, err := client.API().UploadGetFile(ctx, &tg.UploadGetFileRequest{
			Location: file.Location,
			Offset:   0,
			Limit:    1024 * 1024,
		})
		if err != nil && r.Context().Err() == nil && utils.IsDeadEngineError(err) {
			worker.ReportEngineError(err)
			if alt := bot.GetNextHealthyWorker(worker.ID); alt != nil && alt.ID != worker.ID {
				altClient := alt.GetClient()
				if altFile, fErr := utils.FileFromMessage(ctx, altClient, messageID); fErr == nil {
					res, err = altClient.API().UploadGetFile(ctx, &tg.UploadGetFileRequest{
						Location: altFile.Location,
						Offset:   0,
						Limit:    1024 * 1024,
					})
				}
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		result, ok := res.(*tg.UploadFile)
		if !ok {
			http.Error(w, "unexpected response", http.StatusInternalServerError)
			return
		}
		fileBytes := result.GetBytes()
		ctx.Header("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", file.FileName))
		if r.Method != "HEAD" {
			ctx.Data(http.StatusOK, file.MimeType, fileBytes)
		}
		return
	}

	ctx.Header("Accept-Ranges", "bytes")
	var start, end int64
	rangeHeader := r.Header.Get("Range")

	if rangeHeader == "" {
		start = 0
		end = file.FileSize - 1
		w.WriteHeader(http.StatusOK)
	} else {
		ranges, err := range_parser.Parse(file.FileSize, r.Header.Get("Range"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		start = ranges[0].Start
		end = ranges[0].End
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, file.FileSize))
		log.Debug("Content-Range", zap.Int64("start", start), zap.Int64("end", end), zap.Int64("fileSize", file.FileSize))
		w.WriteHeader(http.StatusPartialContent)
	}

	contentLength := end - start + 1
	mimeType := file.MimeType

	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	ctx.Header("Content-Type", mimeType)
	ctx.Header("Content-Length", strconv.FormatInt(contentLength, 10))

	disposition := "inline"

	if ctx.Query("d") == "true" {
		disposition = "attachment"
	}

	ctx.Header("Content-Disposition", fmt.Sprintf("%s; filename=\"%s\"", disposition, file.FileName))

	if r.Method != "HEAD" {
		var workerMu sync.Mutex
		activeWorker := worker
		failover := func(fCtx context.Context, cause error) (*gotgproto.Client, tg.InputFileLocationClass, error) {
			workerMu.Lock()
			defer workerMu.Unlock()

			activeWorker.ReportEngineError(cause)
			alt := bot.GetNextHealthyWorker(activeWorker.ID)
			if alt == nil || alt.ID == activeWorker.ID {
				return nil, nil, cause
			}
			altClient := alt.GetClient()
			altFile, fErr := utils.FileFromMessage(fCtx, altClient, messageID)
			if fErr != nil {
				return nil, nil, fErr
			}
			activeWorker = alt
			return altClient, altFile.Location, nil
		}

		pipe, err := stream.NewStreamPipeWithFailover(ctx, client, file.Location, start, end, log, failover)
		if err != nil {
			log.Error("Failed to create stream pipe", zap.Error(err))
			return
		}
		defer pipe.Close()
		// io.Copy uses StreamPipe.WriteTo directly (zero 32KB intermediate copy)
		// while StreamPipe enforces the exact contentLength byte boundary.
		if _, err := io.Copy(w, pipe); err != nil {
			if !utils.IsClientDisconnectError(err) {
				log.Error("Error while copying stream", zap.Error(err))
			}
		}
	}
}
