# Experiment E — Client Deadline and Server Cancellation

Date: 2026-11-15 (UTC)

Code commit: `1d9263d` (Implement Experiment E cancellation modes)

## Fixed configuration

```text
offered rate      = 200 req/s
workers           = 100
original requests = 2000
service-time      = 100ms
max-inflight      = 10
client deadline   = 30ms
server drain wait = 150ms
retries           = disabled
```

The server's nominal completion capacity is `10 / 0.1s = 100 req/s`. The
offered rate is twice that capacity. Every admitted request needs 100ms, while
the client gives up after 30ms; consequently, a `200` is not expected in
either run.

Each mode was run once against a fresh local mock server. The client waited
150ms after all requests finished before collecting `GET /stats`, allowing E1
work that had already started to finish.

## Server modes

E1 ignores client cancellation and always performs the full service time:

```go
time.Sleep(serviceTime)
```

E2 uses the request context to stop work when its client no longer waits:

```go
select {
case <-time.After(serviceTime):
	// normal completion
case <-r.Context().Done():
	// canceled work
	return
}
```

## Results

| Mode | Actual offered (req/s) | Original | Client 200 | Client 503 | Client deadline exceeded | Other client errors | Server accepted | Server completed | Server canceled | Server overload rejections | Peak in-flight |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| E1: ignore cancellation | 199.99 | 2000 | 0 | 1037 | 963 | 0 | 963 | 963 | 0 | 1037 | 10 |
| E2: honor cancellation | 199.98 | 2000 | 0 | 0 | 2000 | 0 | 2000 | 0 | 2000 | 0 | 7 |

There were no successful client responses in either run, so client success P95
is not applicable. Both runs finished with zero server requests in flight.

## Observation

E1 accepted 963 requests, all of which exceeded the client's 30ms deadline.
Because the server ignored cancellation, it nevertheless completed all 963
100ms units of work. The ten slots remained occupied for their entire service
time and 1,037 requests were rejected with `503`.

E2 accepted all 2,000 requests and canceled every one when its client deadline
expired. No server work ran to the 100ms completion point, and no request was
rejected for lack of an in-flight slot. The peak occupancy fell from 10 to 7,
consistent with slots being released after approximately 30ms rather than
100ms.

**Cancellation therefore did not make an impossible 30ms deadline succeed**; it
prevented the server from completing work after the caller had left and freed
capacity for later requests.
