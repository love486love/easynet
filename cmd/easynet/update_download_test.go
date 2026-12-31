package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 分块预算按最低吞吐估算，1.32 MB 的块应接近 60 秒而不是 10 分钟。
func TestChunkBudget(t *testing.T) {
	oldRate, oldSlack := minChunkRate, chunkBudgetSlack
	minChunkRate, chunkBudgetSlack = 24<<10, 6*time.Second
	t.Cleanup(func() { minChunkRate, chunkBudgetSlack = oldRate, oldSlack })

	got := chunkBudget(1320640)
	if got < 55*time.Second || got > 65*time.Second {
		t.Fatalf("1.32 MB 分块预算应约 60 秒，实际 %v", got)
	}
	if small := chunkBudget(1024); small < chunkBudgetSlack {
		t.Fatalf("小块预算不应小于建连余量，实际 %v", small)
	}
}

func TestProgressReporterRetract(t *testing.T) {
	p := newProgressReporter(1000, nil)
	p.add(100)
	p.retract(40)
	p.mu.Lock()
	got := p.done
	p.mu.Unlock()
	if got != 60 {
		t.Fatalf("回滚后应为 60，实际 %d", got)
	}
	p.retract(1000)
	p.mu.Lock()
	got = p.done
	p.mu.Unlock()
	if got != 0 {
		t.Fatalf("回滚不应小于 0，实际 %d", got)
	}
}

// 被限速的分块到期取消后，downloadRange 应重试并换连接成功，进度不虚高。
func TestDownloadRangeRetriesThrottledChunk(t *testing.T) {
	oldRate, oldSlack := minChunkRate, chunkBudgetSlack
	minChunkRate, chunkBudgetSlack = 1<<30, 150*time.Millisecond
	t.Cleanup(func() { minChunkRate, chunkBudgetSlack = oldRate, oldSlack })
	oldDirect := updateDirect.Load()
	updateDirect.Store(true)
	t.Cleanup(func() { updateDirect.Store(oldDirect) })

	want := 64 * 1024
	payload := []byte(strings.Repeat("abcdefgh", want/8))
	var firstSlow atomic.Bool
	var requests atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		rg := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.SplitN(rg, "-", 2)
		if len(parts) != 2 {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		start, _ := strconv.Atoi(parts[0])
		end, _ := strconv.Atoi(parts[1])
		if end >= len(payload) {
			end = len(payload) - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		// 第一次请求模拟被限速：吐几个字节后挂住，不主动结束。
		if start == 0 && firstSlow.CompareAndSwap(false, true) {
			_, _ = w.Write(payload[:8])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
			return
		}
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	rep := newProgressReporter(int64(want), nil)
	got, err := downloadRange(context.Background(), srv.URL, 0, int64(want-1), rep)
	if err != nil {
		t.Fatalf("限速分块应重试成功: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatal("重试后返回的数据不完整")
	}
	if n := requests.Load(); n < 2 {
		t.Fatalf("应至少请求两次（首次被取消后重试），实际 %d", n)
	}
	rep.mu.Lock()
	done := rep.done
	rep.mu.Unlock()
	if done != int64(want) {
		t.Fatalf("重试后进度应等于分块大小，实际 %d", done)
	}
}
