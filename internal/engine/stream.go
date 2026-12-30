package engine

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"unicode/utf8"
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
		var held []byte // the start of a character split between two reads
		chunk := make([]byte, 16*1024)
		for buf.Len() < maxStreamBytes {
			n, err := resp.Body.Read(chunk)
			if n > 0 {
				buf.Write(chunk[:n])
				held = append(held, chunk[:n]...)
				whole := wholeCharacters(held)
				if whole > 0 {
					in.emit("chunk", string(held[:whole]))
				}
				held = append([]byte(nil), held[whole:]...)
			}
			if err == io.EOF || ctx.Err() != nil {
				break
			}
			if err != nil {
				in.emit("close", "connection lost: "+err.Error())
				return nil, err
			}
		}
		if len(held) > 0 {
			in.emit("chunk", string(held))
		}
		in.emit("close", "stream ended")
		return buf.Bytes(), nil
	}
}

// wholeCharacters returns how much of data can be shown without cutting a
// UTF-8 character that the next read will complete.
func wholeCharacters(data []byte) int {
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if utf8.FullRune(data[i:]) {
				break
			}
			return i
		}
	}
	return len(data)
}
