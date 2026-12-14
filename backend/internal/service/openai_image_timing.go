package service

import (
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

// Timings are relative to one upstream attempt. Transport callbacks can run
// concurrently, including after RoundTrip has returned.
type imageTiming struct {
	start                                    time.Time
	conn, sent, first                        atomic.Int64
	reused                                   atomic.Bool
	headers, downloaded, writeStart, written time.Duration
	downloadBytes                            int
	writeFailed                              bool
}

func (t *imageTiming) trace(req *http.Request) *http.Request {
	t.start = time.Now()
	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			t.reused.Store(info.Reused)
			t.conn.Store(time.Since(t.start).Nanoseconds())
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				t.sent.Store(time.Since(t.start).Nanoseconds())
			}
		},
		GotFirstResponseByte: func() { t.first.CompareAndSwap(0, time.Since(t.start).Nanoseconds()) },
	}
	return req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
}

func imagePhaseMS(start, end time.Duration) int64 {
	if end <= 0 || end < start {
		return -1
	}
	return (end - start).Milliseconds()
}

func (t *imageTiming) log(req *http.Request, resp *http.Response, accountID int64) {
	conn, sent, first := time.Duration(t.conn.Load()), time.Duration(t.sent.Load()), time.Duration(t.first.Load())
	fields := []zap.Field{
		zap.Int64("account_id", accountID), zap.String("pool", OpenAITransportFromContext(req.Context()).Pool),
		zap.Int64("total_ms", time.Since(t.start).Milliseconds()),
		zap.Int64("request_bytes", req.ContentLength),
	}
	if conn > 0 {
		fields = append(fields, zap.Bool("connection_reused", t.reused.Load()), zap.Int64("acquire_conn_ms", conn.Milliseconds()), zap.Int64("upload_ms", imagePhaseMS(conn, sent)))
	}
	if sent > 0 {
		fields = append(fields, zap.Int64("wait_first_byte_ms", imagePhaseMS(sent, first)))
	}
	if resp != nil {
		fields = append(fields, zap.String("protocol", resp.Proto), zap.Int("upstream_status", resp.StatusCode), zap.Int64("headers_ms", t.headers.Milliseconds()))
	}
	if t.downloaded > 0 {
		fields = append(fields, zap.Int64("download_ms", imagePhaseMS(t.headers, t.downloaded)), zap.Int("response_bytes", t.downloadBytes))
	}
	if t.written > 0 {
		fields = append(fields, zap.Int64("write_ms", imagePhaseMS(t.writeStart, t.written)), zap.Bool("write_failed", t.writeFailed))
	}
	logger.FromContext(req.Context()).Info("openai.images.transport", fields...)
}
