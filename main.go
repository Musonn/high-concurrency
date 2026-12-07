package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"
)

type requestResult struct {
	statusCode int
	err        error
	duration   time.Duration
}

type serverStats struct {
	AcceptedWork       int64 `json:"accepted_work"`
	CompletedWork      int64 `json:"completed_work"`
	CanceledWork       int64 `json:"canceled_work"`
	OverloadRejections int64 `json:"overload_rejections"`
	RateRejections     int64 `json:"rate_rejections"`
	InFlight           int64 `json:"in_flight"`
	MaxInFlight        int64 `json:"max_in_flight"`
}

func fetch(client *http.Client, url string, deadline time.Duration) requestResult {
	startedAt := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return requestResult{err: err, duration: time.Since(startedAt)}
	}

	resp, err := client.Do(req)
	if err != nil {
		return requestResult{err: err, duration: time.Since(startedAt)}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return requestResult{statusCode: resp.StatusCode, duration: time.Since(startedAt)}
}

func percentile(durations []time.Duration, percent int) time.Duration {
	if len(durations) == 0 {
		return 0
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	return durations[(len(durations)*percent+99)/100-1]
}

func getServerStats(client *http.Client, statsURL string) (serverStats, error) {
	resp, err := client.Get(statsURL)
	if err != nil {
		return serverStats{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return serverStats{}, fmt.Errorf("stats endpoint returned %s", resp.Status)
	}

	var stats serverStats
	if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
		return serverStats{}, err
	}
	return stats, nil
}

func main() {
	rate := flag.Int("rate", 200, "offered original requests per second")
	requests := flag.Int("requests", 2000, "number of original requests")
	burst := flag.Int("burst", 0, "requests to dispatch immediately before rate-paced requests")
	workers := flag.Int("workers", 100, "number of concurrent client workers")
	deadline := flag.Duration("deadline", 30*time.Millisecond, "per-request client deadline")
	workURL := flag.String("url", "http://127.0.0.1:8080/work", "work endpoint URL")
	statsURL := flag.String("stats-url", "http://127.0.0.1:8080/stats", "server metrics endpoint URL")
	drainWait := flag.Duration("drain-wait", 150*time.Millisecond, "wait after client completion before reading server metrics")
	flag.Parse()

	if *rate <= 0 || *requests <= 0 || *burst < 0 || *burst > *requests || *workers <= 0 || *deadline <= 0 || *drainWait < 0 {
		fmt.Fprintln(os.Stderr, "rate, requests, workers, and deadline must be greater than zero; burst must be between zero and requests; drain-wait must not be negative")
		os.Exit(2)
	}

	jobs := make(chan struct{}, *requests)
	results := make(chan requestResult)
	client := &http.Client{}
	var workersWG sync.WaitGroup

	for range *workers {
		workersWG.Add(1)
		go func() {
			defer workersWG.Done()
			for range jobs {
				results <- fetch(client, *workURL, *deadline)
			}
		}()
	}

	productionDuration := make(chan time.Duration, 1)
	go func() {
		startedAt := time.Now()
		for range *burst {
			jobs <- struct{}{}
		}
		ticker := time.NewTicker(time.Second / time.Duration(*rate))
		defer ticker.Stop()
		for range *requests - *burst {
			<-ticker.C
			jobs <- struct{}{}
		}
		close(jobs)
		productionDuration <- time.Since(startedAt)
	}()

	go func() {
		workersWG.Wait()
		close(results)
	}()

	var okCount, unavailableCount, rateLimitedCount, deadlineExceeded, otherErrors int
	var successfulLatencies []time.Duration
	for outcome := range results {
		switch {
		case outcome.err != nil && errors.Is(outcome.err, context.DeadlineExceeded):
			deadlineExceeded++
		case outcome.err != nil:
			otherErrors++
		case outcome.statusCode == http.StatusOK:
			okCount++
			successfulLatencies = append(successfulLatencies, outcome.duration)
		case outcome.statusCode == http.StatusServiceUnavailable:
			unavailableCount++
		case outcome.statusCode == http.StatusTooManyRequests:
			rateLimitedCount++
		default:
			otherErrors++
		}
	}

	duration := <-productionDuration
	if *drainWait > 0 {
		time.Sleep(*drainWait)
	}
	stats, statsErr := getServerStats(client, *statsURL)

	if *burst > 0 {
		fmt.Printf("Burst requests: %d\n", *burst)
		fmt.Printf("Actual sustained offered rate: %.2f requests/sec\n", float64(*requests-*burst)/duration.Seconds())
	} else {
		fmt.Printf("Actual offered rate: %.2f requests/sec\n", float64(*requests)/duration.Seconds())
	}
	fmt.Printf("Original requests: %d\n", *requests)
	fmt.Printf("Client 200 responses: %d\n", okCount)
	fmt.Printf("Client 503 responses: %d\n", unavailableCount)
	fmt.Printf("Client 429 responses: %d\n", rateLimitedCount)
	fmt.Printf("Client deadline exceeded: %d\n", deadlineExceeded)
	fmt.Printf("Other client errors: %d\n", otherErrors)
	fmt.Printf("Client success P50: %v\n", percentile(successfulLatencies, 50))
	fmt.Printf("Client success P95: %v\n", percentile(successfulLatencies, 95))
	if statsErr != nil {
		fmt.Printf("Server metrics error: %v\n", statsErr)
		return
	}

	fmt.Printf("Server accepted work: %d\n", stats.AcceptedWork)
	fmt.Printf("Server completed work: %d\n", stats.CompletedWork)
	fmt.Printf("Server canceled work: %d\n", stats.CanceledWork)
	fmt.Printf("Server overload rejections: %d\n", stats.OverloadRejections)
	fmt.Printf("Server rate rejections: %d\n", stats.RateRejections)
	fmt.Printf("Server in-flight: %d\n", stats.InFlight)
	fmt.Printf("Server max in-flight: %d\n", stats.MaxInFlight)
}
