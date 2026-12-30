package engine

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
)

// maxStreamBytes bounds how much of an endless stream is kept in memory.
const maxStreamBytes = 32 << 20

func isStreaming(resp *http.Response) bool {
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch mediaType {
	case "text/event-stream", "application/x-ndjson", "application/stream+json", "application/jsonl":
		return true
	}
	return false
}

// readStreaming reports chunks as they arrive. Streams usually have no end,
// so cancelling or timing out returns what was received instead of failing.
func readStreaming(in Input) func(context.Context, *http.Response) ([]byte, error) {
	return func(ctx context.Context, resp *http.Response) ([]byte, error) {
		if !isStreaming(resp) {
			if in.ReadBody != nil {
				return in.ReadBody(ctx, resp)
			}
			return io.ReadAll(resp.Body)
		}
		in.emit("open", resp.Status)
		var buf bytes.Buffer
		chunk := make([]byte, 16*1024)
		for buf.Len() < maxStreamBytes {
			n, err := resp.Body.Read(chunk)
			if n > 0 {
				buf.Write(chunk[:n])
				in.emit("chunk", string(chunk[:n]))
			}
			if err == io.EOF || ctx.Err() != nil {
				break
			}
			if err != nil {
				return nil, err
			}
		}
		in.emit("close", "stream ended")
		return buf.Bytes(), nil
	}
}
