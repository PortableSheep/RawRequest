package app

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"
)

// cancelRequest is the internal cancellation façade used by App's
// service-server endpoint (service_server.go). Registration and cleanup for
// in-flight requests happen via a.cancels.Track at each execution call site
// (run.go, loadtest.go); cancelRequest only needs to look up
// and invoke the registered cancel func, which
// internal/cancelregistry.Registry does safely for concurrent use.
func (a *App) cancelRequest(requestID string) {
	a.cancels.Cancel(requestID)
}

func (a *App) readBodyWithProgress(ctx context.Context, resp *http.Response, requestID string) ([]byte, error) {
	contentLength := resp.ContentLength

	const progressThreshold = 100 * 1024

	if contentLength > 0 && contentLength < progressThreshold {
		return io.ReadAll(resp.Body)
	}

	var buf bytes.Buffer
	if contentLength > 0 {
		buf.Grow(int(contentLength))
	}

	chunk := make([]byte, 32*1024)
	var totalRead int64
	lastEmit := time.Now()
	const emitInterval = 100 * time.Millisecond

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		n, err := resp.Body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			totalRead += int64(n)

			if requestID != "" && time.Since(lastEmit) >= emitInterval {
				a.emitDownloadProgress(requestID, totalRead, contentLength)
				lastEmit = time.Now()
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}

	if requestID != "" && contentLength > progressThreshold {
		a.emitDownloadProgress(requestID, totalRead, contentLength)
	}

	return buf.Bytes(), nil
}

func (a *App) emitDownloadProgress(requestID string, downloaded, total int64) {
	a.emitEvent("request:download-progress", map[string]any{
		"requestId":  requestID,
		"downloaded": downloaded,
		"total":      total,
	})
}
