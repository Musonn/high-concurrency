package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync/atomic"
	"time"
)

const defaultServiceTime = 20 * time.Millisecond

type serverMetrics struct {
	acceptedWork       atomic.Int64
	completedWork      atomic.Int64
	canceledWork       atomic.Int64
	overloadRejections atomic.Int64
	inFlight           atomic.Int64
	maxInFlight        atomic.Int64
}

type metricsSnapshot struct {
	AcceptedWork       int64 `json:"accepted_work"`
	CompletedWork      int64 `json:"completed_work"`
	CanceledWork       int64 `json:"canceled_work"`
	OverloadRejections int64 `json:"overload_rejections"`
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
		InFlight:           m.inFlight.Load(),
		MaxInFlight:        m.maxInFlight.Load(),
	}
}

func workHandler(serviceTime time.Duration, maxInFlight int, honorCancellation bool, metrics *serverMetrics) http.HandlerFunc {
	var slots chan struct{}
	if maxInFlight > 0 {
		slots = make(chan struct{}, maxInFlight)
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if slots != nil {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				metrics.overloadRejections.Add(1)
				w.Header().Set("Retry-After", "1")
				http.Error(w, "server overloaded; retry later", http.StatusServiceUnavailable)
				return
			}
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
	honorCancellation := flag.Bool("honor-cancellation", false, "stop work when the request context is canceled")
	flag.Parse()

	if *serviceTime < 0 || *maxInFlight < 0 {
		log.Fatal("service-time and max-inflight must not be negative")
	}

	metrics := &serverMetrics{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("GET /work", workHandler(*serviceTime, *maxInFlight, *honorCancellation, metrics))
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(metrics.snapshot())
	})

	server := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 2 * time.Second,
	}

	log.Printf("mock server listening on http://%s/work (service time: %s, max in-flight: %d, honor cancellation: %t)", *addr, *serviceTime, *maxInFlight, *honorCancellation)
	log.Fatal(server.ListenAndServe())
}
