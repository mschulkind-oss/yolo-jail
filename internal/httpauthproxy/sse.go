package httpauthproxy

import (
	"io"
	"mime"
	"net/http"
	"strings"
)

const sseReadBufferSize = 4096

// isEventStream reports whether a Content-Type header value designates Server-Sent Events
// (`text/event-stream`).
func isEventStream(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "text/event-stream")
}

// streamEventResponse writes an SSE upstream response body to w without response
// buffering, flushing after headers and after every chunk read from body.
func streamEventResponse(w http.ResponseWriter, body io.Reader) {
	flusher, canFlush := w.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}
	buf := make([]byte, sseReadBufferSize)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}
