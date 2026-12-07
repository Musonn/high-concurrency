# Next Lesson: Shared State and Lock Contention

This is the topic I recommend tackling next.

So far, your high-concurrency code has shared one characteristic:

```plaintext
many goroutines
↓
but they rarely compete for the same mutable data
```

In a real service, you will soon encounter code such as:

```go
map[string]User
```

or:

```go
counter++
```

or:

```vbnet
cache.Get(key)
cache.Set(key, value)
```

That introduces a new bottleneck:

```plaintext
100 goroutines
      ↓
    Mutex
      ↓
shared state
```

Even when CPU and network capacity remain available, one lock can serialize an
entire system.

For the next stage, I recommend **Experiment G — Lock Contention**, covering:

```plaintext
data race
sync.Mutex
sync.RWMutex
sync/atomic
critical section
lock contention
race detector
mutex profile
```

The key question changes from:

> “How many goroutines can I run at once?”

to:

> **“When these goroutines run concurrently, will they all eventually block on the same lock?”**

This is the next step from network and I/O concurrency into Go's core
concurrency-performance problems.
