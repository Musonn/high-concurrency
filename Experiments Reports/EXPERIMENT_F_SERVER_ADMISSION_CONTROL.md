# Experiment F — Server Admission Control

Date: 2026-12-07 (UTC)

Code baseline: `ccacc32` (Implement Experiment F admission controls)

## Fixed configuration

```text
service-time          = 100ms
concurrency limit     = 10 requests when enabled
rate limit            = 100 requests/s when enabled
rate-bucket burst     = 20 tokens when enabled
burst workload        = 200 requests
sustained workload    = 300 requests/s for 10 seconds (3,000 requests)
total offered         = 3,200 requests
client workers        = 200
client deadline       = 2s
retries               = disabled
```

Each policy was run once against a fresh local mock server. The client sent its
200-request burst before beginning the sustained phase and waited 250ms after
client completion before reading final server metrics. The observed sustained
offered rates were 299.97 req/s (F1), 299.87 req/s (F2), and 300.00 req/s
(F3).

The concurrency gate is evaluated first. A request rejected because no slot is
free receives `503` and consumes no rate token. A request that has a slot but
cannot obtain a token releases the slot and receives `429`.

## Policies

| Policy | Concurrency limit | Rate limit |
|---|---:|---:|
| F1 — Concurrency only | 10 | Disabled |
| F2 — Rate only | Disabled | 100 req/s, burst 20 |
| F3 — Both | 10 | 100 req/s, burst 20 |

## Results

| Policy | Offered | Client 200 | Client 429 | Client 503 | Server admitted | Completed | 429 rate rejected | 503 concurrency rejected | Peak in-flight | Success P50 | Success P95 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| F1 — Concurrency only | 3200 | 972 | 0 | 2228 | 972 | 972 | 0 | 2228 | 10 | 100.689982ms | 101.338351ms |
| F2 — Rate only | 3200 | 1019 | 2181 | 0 | 1019 | 1019 | 2181 | 0 | 29 | 100.690108ms | 101.335233ms |
| F3 — Both | 3200 | 973 | 0 | 2227 | 973 | 973 | 0 | 2227 | 10 | 100.688087ms | 101.341377ms |

There were no deadline failures or other client errors, and every run drained
to zero in-flight work before its final metrics snapshot.

## Sustained-phase server snapshots

Each cell is `completed / in-flight / 429 / 503` at the indicated second.

| Elapsed | F1 — Concurrency only | F2 — Rate only | F3 — Both |
|---:|---:|---:|---:|
| 1s | 90 / 10 / 0 / 402 | 108 / 10 / 381 / 0 | 90 / 10 / 0 / 402 |
| 2s | 190 / 10 / 0 / 605 | 210 / 10 / 583 / 0 | 190 / 10 / 0 / 606 |
| 3s | 287 / 10 / 0 / 813 | 311 / 10 / 786 / 0 | 286 / 10 / 0 / 815 |
| 4s | 383 / 9 / 0 / 1021 | 412 / 10 / 989 / 0 | 384 / 9 / 0 / 1022 |
| 5s | 481 / 10 / 0 / 1227 | 514 / 10 / 1191 / 0 | 482 / 10 / 0 / 1229 |
| 6s | 580 / 10 / 0 / 1432 | 615 / 10 / 1393 / 0 | 581 / 10 / 0 / 1434 |
| 7s | 680 / 10 / 0 / 1636 | 716 / 10 / 1596 / 0 | 680 / 10 / 0 / 1639 |
| 8s | 780 / 10 / 0 / 1840 | 817 / 10 / 1799 / 0 | 780 / 10 / 0 / 1843 |
| 9s | 877 / 10 / 0 / 2047 | 919 / 10 / 2001 / 0 | 878 / 10 / 0 / 2049 |
| 10s | 972 / 0 / 0 / 2228 | 1019 / 0 / 2181 / 0 | 973 / 0 / 0 / 2227 |

## Observation

F1 exhausted the ten execution slots, whereas F2 exhausted available rate
tokens. F3 closely resembled F1 because the initial 200-request burst filled
all ten slots. With 100ms service time, the concurrency limit supplies roughly
`10 / 0.1s = 100 req/s` of capacity—the same as the token refill rate. The
slots therefore remained full before the token bucket could become the
limiting gate.

The two limits become independently visible when their thresholds differ. For
example, a higher concurrency limit or shorter service time would allow the
rate limit to bind first.

## Result

The rate limiter controls how quickly new work may be admitted. It bounds
traffic volume over time and can enforce API quotas, fairness, and a controlled
burst allowance.

The concurrency limiter controls how much work may execute at once. It bounds
the resources consumed by active work, including memory, database connections,
CPU-intensive processing, and downstream connections.

In a real system, service time varies. If requests complete faster than 100ms,
the server can free slots quickly enough for the rate limit to become the
binding control. If requests take longer than 100ms, slots remain occupied for
longer and the concurrency limit becomes the binding control. Using both limits
therefore protects both the admission rate and the amount of active work.
