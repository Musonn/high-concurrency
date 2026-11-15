# Next Lesson — Experiment F: Server Admission Control

D4 used a token bucket to control retry traffic. Experiment F promotes that
idea to server admission control and compares it with an in-flight concurrency
limit.

The question is:

> Why does a production service sometimes need both a rate limit and a
> concurrency limit?

## Goal

Use burst traffic to separate two different protections:

- A **rate limit** controls how quickly new work is admitted over time.
- A **concurrency limit** caps how much work can be executing at one instant.

Neither one fully provides the other protection.

## Fixed server configuration

```ini
service-time            = 100ms
concurrency limit       = 10 requests
rate limit              = 100 requests/s
rate-bucket burst size  = 20 tokens
```

The service can complete about `10 / 0.1s = 100 req/s` when every admitted
request takes 100ms. The token bucket starts full, refills at 100 tokens/s,
and never holds more than 20 tokens.

Use `429 Too Many Requests` for a rate-limit rejection and `503 Service
Unavailable` for a concurrency-limit rejection so the two decisions are
observable separately.

## Workload

Disable retries. Give the client a deadline comfortably above the service time
(for example, 2s) so client cancellation does not affect this experiment.

Run two phases for every policy:

1. **Burst phase:** send 200 requests simultaneously at time zero.
2. **Sustained phase:** immediately send requests at 300 req/s for 10 seconds.

Start each policy with a fresh server process so counters and rate-bucket
tokens begin at the same state.

## Admission policies

### F1 — Concurrency limit only

```text
concurrency limit = 10
rate limit        = disabled
```

Admission rule:

```text
free execution slot → admit
no free slot        → 503
```

Expected burst behavior: at most 10 requests begin work; the rest are rejected
immediately. This protects memory, connections, CPU, and other resources tied
to in-flight work, but it does not smooth the arrival rate.

### F2 — Rate limit only

```text
concurrency limit = disabled
rate limit        = 100 req/s, burst 20
```

Admission rule:

```text
rate token available → consume token → admit
no rate token        → 429
```

Expected burst behavior: up to 20 requests begin work immediately because the
bucket begins full. The long-term admission rate is bounded to 100 req/s, but
there is no bound on simultaneously executing work beyond the token bucket's
burst allowance. A larger burst setting or slower requests could therefore
create too much in-flight work.

### F3 — Both limits together

```text
concurrency limit = 10
rate limit        = 100 req/s, burst 20
```

For a request to be admitted, it must pass both gates. Check concurrency first;
if a slot is available, take a rate token. If no token is available, release
the slot and return `429`. If no slot is available, return `503` without
consuming a rate token.

Expected burst behavior: no more than 10 requests execute concurrently, even
though the rate bucket has 20 initial tokens. Over time, admitted work also
cannot exceed the 100 req/s policy.

## Measurements

Record these server counters for every run:

| Policy | Offered | Admitted | Completed | 429 rate rejected | 503 concurrency rejected | Peak in-flight | Completion P50 | Completion P95 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| F1 Concurrency only |  |  |  |  |  |  |  |  |
| F2 Rate only |  |  |  |  |  |  |  |  |
| F3 Both |  |  |  |  |  |  |  |  |

Also record a small time series during the sustained phase (for example, once
per second): current in-flight requests, completed requests, rate rejections,
and concurrency rejections. The time series makes the initial burst and token
refill behavior visible instead of hiding it in totals.

## Decision guide

| Limit | Protects best | Does not guarantee |
|---|---|---|
| Rate limit | Fair or predictable long-term arrival rate | A small number of requests in flight during a permitted burst |
| Concurrency limit | Bounded memory, connections, and active work | A smooth or fair arrival rate over time |
| Both | Bounded arrival rate and bounded active work | Successful requests when the configured capacity is insufficient |

The expected conclusion is that the token bucket absorbs a controlled short
burst and enforces a sustained rate, while the concurrency limit prevents that
burst from turning into excessive simultaneous server work. Together they
provide complementary admission control.
