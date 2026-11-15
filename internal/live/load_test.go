package live

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hkaur2525/feelio/internal/store"
)

// TestLoadManyConcurrentCalls simulates a busy instance: hundreds of simultaneous
// calls streaming audio, all finishing cleanly with their own transcript, no
// leaked slots and no leaked goroutines. It uses the fake model and a real
// PostgreSQL. Skipped unless FEELIO_LOAD_TEST=1 (it takes a while).
//
//	FEELIO_LOAD_TEST=1 FEELIO_LOAD_CALLS=200 go test -race -run TestLoad -timeout 10m ./internal/live/
func TestLoadManyConcurrentCalls(t *testing.T) {
	if os.Getenv("FEELIO_LOAD_TEST") != "1" {
		t.Skip("set FEELIO_LOAD_TEST=1 to run")
	}
	n := 200
	if v := os.Getenv("FEELIO_LOAD_CALLS"); v != "" {
		fmt.Sscanf(v, "%d", &n)
	}
	h := newHarness(t, func(o *Options) {
		o.MaxConcurrent = n + 10
		o.CheckpointEvery = time.Second
		o.SummaryTimeout = 20 * time.Second
	})
	calls := make([]store.Call, n)
	for i := range calls {
		calls[i] = h.newCall()
	}
	baseline := runtime.NumGoroutine()
	var peak int
	var peakMu sync.Mutex
	stopSampler := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopSampler:
				return
			case <-time.After(50 * time.Millisecond):
				a := h.mgr.ActiveCalls()
				peakMu.Lock()
				if a > peak {
					peak = a
				}
				peakMu.Unlock()
			}
		}
	}()

	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := h.dialQuiet(calls[i], errs)
			if c == nil {
				return
			}
			chunk := make([]byte, 1920) // 40 ms of audio, what the browser sends
			for j := 0; j < 120; j++ {  // ~ a few seconds of speech at 2 ms spacing
				if err := c.conn.WriteMessage(websocket.BinaryMessage, chunk); err != nil {
					errs <- fmt.Errorf("call %d write: %w", i, err)
					return
				}
				time.Sleep(2 * time.Millisecond)
			}
			_ = c.conn.WriteJSON(map[string]string{"type": "end"})
			deadline := time.After(60 * time.Second)
			for {
				select {
				case m := <-c.msgs:
					if m.err != nil {
						errs <- fmt.Errorf("call %d closed early: %v", i, m.err)
						return
					}
					if m.json.Type == "ended" {
						return
					}
				case <-deadline:
					errs <- fmt.Errorf("call %d never ended", i)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(stopSampler)
	close(errs)
	var failed []string
	for err := range errs {
		failed = append(failed, err.Error())
	}
	if len(failed) > 0 {
		t.Fatalf("%d/%d calls failed, first: %s", len(failed), n, failed[0])
	}
	elapsed := time.Since(start)

	completed := 0
	for _, c := range calls {
		g := h.waitSummary(c.ID, "ready")
		if g.Status == "completed" && len(transcriptOf(t, g)) == 3 {
			completed++
		}
	}
	if completed != n {
		t.Fatalf("only %d/%d calls completed with a 3-turn transcript and summary", completed, n)
	}
	if h.mgr.ActiveCalls() != 0 {
		t.Fatalf("leaked %d call slots", h.mgr.ActiveCalls())
	}

	// Goroutines must drain back near the baseline once every call has ended.
	eventually(t, 15*time.Second, func() bool { return runtime.NumGoroutine() <= baseline+n/10+20 }, "goroutines to drain")
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	peakMu.Lock()
	defer peakMu.Unlock()
	t.Logf("load: %d calls in %v, peak concurrent=%d, goroutines %d -> %d, heap=%d MiB",
		n, elapsed.Round(10*time.Millisecond), peak, baseline, runtime.NumGoroutine(), ms.HeapAlloc>>20)
	if peak < n/2 {
		t.Errorf("calls were not actually concurrent (peak %d of %d)", peak, n)
	}
}
