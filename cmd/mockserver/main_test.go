package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func serve(handler http.Handler) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/work", nil))
	return recorder
}

func TestRateLimitRejectsAfterBurst(t *testing.T) {
	metrics := &serverMetrics{}
	handler := workHandler(0, 0, 100, 2, false, metrics)

	if got := serve(handler).Code; got != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", got)
	}
	if got := serve(handler).Code; got != http.StatusOK {
		t.Fatalf("second request status = %d, want 200", got)
	}
	if got := serve(handler).Code; got != http.StatusTooManyRequests {
		t.Fatalf("third request status = %d, want 429", got)
	}

	stats := metrics.snapshot()
	if stats.AcceptedWork != 2 || stats.RateRejections != 1 {
		t.Fatalf("metrics = %+v, want 2 accepted and 1 rate rejection", stats)
	}
}

func TestConcurrencyRejectionDoesNotConsumeRateToken(t *testing.T) {
	metrics := &serverMetrics{}
	handler := workHandler(100*time.Millisecond, 1, 1, 1, false, metrics)
	done := make(chan struct{})
	go func() {
		serve(handler)
		close(done)
	}()

	deadline := time.Now().Add(time.Second)
	for metrics.inFlight.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("first request did not start")
		}
		time.Sleep(time.Millisecond)
	}

	if got := serve(handler).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("concurrent request status = %d, want 503", got)
	}
	<-done
	if got := serve(handler).Code; got != http.StatusTooManyRequests {
		t.Fatalf("request after slot release status = %d, want 429", got)
	}

	stats := metrics.snapshot()
	if stats.OverloadRejections != 1 || stats.RateRejections != 1 {
		t.Fatalf("metrics = %+v, want one rejection of each kind", stats)
	}
}
