package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const defaultServiceTime = 20 * time.Millisecond

type serverMetrics struct {
	acceptedWork       atomic.Int64
	completedWork      atomic.Int64
	canceledWork       atomic.Int64
	overloadRejections atomic.Int64 // Kept for compatibility; counts concurrency rejections.
	rateRejections     atomic.Int64
	inFlight           atomic.Int64
	maxInFlight        atomic.Int64
}

type metricsSnapshot struct {
	AcceptedWork       int64 `json:"accepted_work"`
	CompletedWork      int64 `json:"completed_work"`
	CanceledWork       int64 `json:"canceled_work"`
	OverloadRejections int64 `json:"overload_rejections"`
	RateRejections     int64 `json:"rate_rejections"`
	InFlight           int64 `json:"in_flight"`
	MaxInFlight        int64 `json:"max_in_flight"`
}

func (m *serverMetrics) startWork() {
	inFlight := m.inFlight.Add(1)
	for {
		currentMax := m.maxInFlight.Load()
		if inFlight <= currentMax || m.maxInFlight.CompareAndSwap(currentMax, inFlight) {
			return
		}
	}
}

func (m *serverMetrics) finishWork() {
	m.inFlight.Add(-1)
}

func (m *serverMetrics) snapshot() metricsSnapshot {
	return metricsSnapshot{
		AcceptedWork:       m.acceptedWork.Load(),
		CompletedWork:      m.completedWork.Load(),
		CanceledWork:       m.canceledWork.Load(),
		OverloadRejections: m.overloadRejections.Load(),
		RateRejections:     m.rateRejections.Load(),
		InFlight:           m.inFlight.Load(),
		MaxInFlight:        m.maxInFlight.Load(),
	}
}

// tokenBucket admits up to burst requests at once, then replenishes tokens at
// ratePerSecond. It is safe for concurrent HTTP handlers.
type tokenBucket struct {
	ratePerSecond float64
	burst         float64
	tokens        float64
	lastRefill    time.Time
	mu            sync.Mutex
}

func newTokenBucket(ratePerSecond, burst int) *tokenBucket {
	if ratePerSecond <= 0 {
		return nil
	}
	return &tokenBucket{
		ratePerSecond: float64(ratePerSecond),
		burst:         float64(burst),
		tokens:        float64(burst),
		lastRefill:    time.Now(),
	}
}

func (b *tokenBucket) take() bool {
	if b == nil {
		return true
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	b.tokens = min(b.burst, b.tokens+now.Sub(b.lastRefill).Seconds()*b.ratePerSecond)
	b.lastRefill = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func workHandler(serviceTime time.Duration, maxInFlight int, rateLimit, rateBurst int, honorCancellation bool, metrics *serverMetrics) http.HandlerFunc {
	var slots chan struct{}
	if maxInFlight > 0 {
		slots = make(chan struct{}, maxInFlight)
	}
	bucket := newTokenBucket(rateLimit, rateBurst)

	return func(w http.ResponseWriter, r *http.Request) {
		acquiredSlot := false
		if slots != nil {
			select {
			case slots <- struct{}{}:
				acquiredSlot = true
			default:
				metrics.overloadRejections.Add(1)
				w.Header().Set("Retry-After", "1")
				http.Error(w, "server overloaded; retry later", http.StatusServiceUnavailable)
				return
			}
		}
		if !bucket.take() {
			if acquiredSlot {
				<-slots
			}
			metrics.rateRejections.Add(1)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "rate limit exceeded; retry later", http.StatusTooManyRequests)
			return
		}
		if acquiredSlot {
			defer func() { <-slots }()
		}
		metrics.acceptedWork.Add(1)
		metrics.startWork()
		defer metrics.finishWork()

		if honorCancellation {
			select {
			case <-time.After(serviceTime):
				metrics.completedWork.Add(1)
			case <-r.Context().Done():
				metrics.canceledWork.Add(1)
				return
			}
		} else {
			time.Sleep(serviceTime)
			metrics.completedWork.Add(1)
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintln(w, "ok")
	}
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address for the mock server to listen on")
	serviceTime := flag.Duration("service-time", defaultServiceTime, "fixed processing time for each request")
	maxInFlight := flag.Int("max-inflight", 0, "maximum concurrent requests; 0 disables overload rejection")
	rateLimit := flag.Int("rate-limit", 0, "maximum admitted requests per second; 0 disables rate limiting")
	rateBurst := flag.Int("rate-burst", 0, "maximum initial rate-limit burst; required when rate-limit is enabled")
	honorCancellation := flag.Bool("honor-cancellation", false, "stop work when the request context is canceled")
	flag.Parse()

	if *serviceTime < 0 || *maxInFlight < 0 || *rateLimit < 0 || *rateBurst < 0 {
		log.Fatal("service-time, max-inflight, rate-limit, and rate-burst must not be negative")
	}
	if *rateLimit > 0 && *rateBurst == 0 {
		log.Fatal("rate-burst must be greater than zero when rate-limit is enabled")
	}

	metrics := &serverMetrics{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("GET /work", workHandler(*serviceTime, *maxInFlight, *rateLimit, *rateBurst, *honorCancellation, metrics))
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(metrics.snapshot())
	})

	server := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
	}

	log.Printf("mock server listening on http://%s/work (service time: %s, max in-flight: %d, rate limit: %d/s, rate burst: %d, honor cancellation: %t)", *addr, *serviceTime, *maxInFlight, *rateLimit, *rateBurst, *honorCancellation)
	log.Fatal(server.ListenAndServe())
}
