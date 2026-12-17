package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

var errLineTooLong = errors.New("SSE 行长度超过上限")

// readLineLimited 读取一行（以 \n 结尾），累计长度超过 max 时立即返回 errLineTooLong。
// 超限时返回 nil 行（不返回半行），调用方不应把残缺数据转发给客户端（F06）。
func readLineLimited(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if len(buf)+len(chunk) > max {
				return nil, errLineTooLong
			}
			buf = append(buf, chunk...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, err
	}
}

// pipeStream 把上游 SSE 逐行原样转发给客户端，边转发边解析 usage。
func (s *Server) pipeStream(w http.ResponseWriter, r *http.Request, t *ctxTracker, resp *http.Response) {
	flusher, _ := w.(http.Flusher)
	h := w.Header()
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "text/event-stream; charset=utf-8"
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	if flusher != nil {
		flusher.Flush()
	}
	t.statusCode = resp.StatusCode

	tracker := NewStreamUsageTracker(t.endpoint)
	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	firstByte := true

	for {
		line, rerr := readLineLimited(reader, s.cfg.Relay.StreamLineMaxBytes)
		if errors.Is(rerr, errLineTooLong) {
			// 超长行不转发（避免写出半行破坏 SSE 事件）
			t.errorCode = "upstream_line_too_long"
			t.errorMessage = "上游返回的单行数据超过上限"
			break
		}
		if len(line) > 0 {
			if firstByte {
				t.ttftMs = int(time.Since(t.start).Milliseconds())
				firstByte = false
			}
			tracker.FeedLine(line)
			if !t.checkpoint(tracker) {
				t.usage = t.savedUsage
				return
			}
			if _, werr := w.Write(line); werr != nil {
				// 客户端断开
				t.errorCode = "client_disconnected"
				t.errorMessage = "客户端提前断开连接"
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			if r.Context().Err() != nil {
				t.errorCode = "client_disconnected"
				t.errorMessage = "客户端提前断开连接"
			} else {
				t.errorCode = "upstream_stream_error"
				t.errorMessage = rerr.Error()
			}
			break
		}
	}

	t.usage = tracker.Result(t.estPrompt, s.cfg.Relay.EstimateCharsPerToken)
}

// ============================ 响应输出工具 ============================

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		b = []byte(`{"error":{"message":"序列化响应失败","type":"server_error"}}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func writeRawJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}

func errorTypeFor(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusNotFound:
		return "not_found_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status == http.StatusPaymentRequired:
		return "insufficient_quota"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

func writeOpenAIError(w http.ResponseWriter, status int, code, message string) {
	body := map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errorTypeFor(status),
			"param":   nil,
			"code":    code,
		},
	}
	writeJSON(w, status, body)
}

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

func bytesContains(b []byte, sub string) bool { return bytes.Contains(b, []byte(sub)) }

// Save the first event, first text, periodic progress and authoritative usage
// before delivery. Never let a live stream compete with the recovery worker.
func (t *ctxTracker) checkpoint(tracker *StreamUsageTracker) bool {
	if tracker.dataSeen == 0 {
		return true
	}
	if !t.lastSaved.IsZero() && !tracker.found && time.Since(t.lastSaved) < time.Second && (tracker.outputBytes == 0 || t.savedUsage.Completion > 0) {
		return true
	}
	ui := tracker.Result(t.estPrompt, t.s.cfg.Relay.EstimateCharsPerToken)
	if ui == t.savedUsage {
		return true
	}
	req := t.settlement(ui)
	req.ErrorCode = "stream_interrupted"
	req.ErrorMessage = "Recovered stream from last durable usage checkpoint"
	payload, err := json.Marshal(req)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = t.s.st.SaveStreamCheckpoint(ctx, t.reqID, payload, t.recoverAt)
	}
	if err != nil {
		t.s.log.Error("stream checkpoint failed", "request_id", t.reqID, "err", err)
		t.errorCode = "checkpoint_failed"
		t.errorMessage = "Unable to persist stream usage"
		return false
	}
	t.lastSaved = time.Now()
	t.savedUsage = ui
	return true
}
