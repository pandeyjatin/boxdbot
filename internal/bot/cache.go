package bot

import (
	"sync"
	"time"
)

// cache keeps recent answers in memory. Whatever it returns is shared, so callers
// must not change it.
type cache[K comparable, V any] struct {
	ttl  time.Duration
	max  int         // total size to keep
	size func(V) int // nil counts every value as 1

	mu    sync.Mutex
	items map[K]cached[V]
	total int
	drops int // how often something was dropped
}

type cached[V any] struct {
	val   V
	size  int
	until time.Time
}

func (c *cache[K, V]) peek(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	x, ok := c.items[k]
	if !ok || time.Now().After(x.until) {
		var none V
		return none, false
	}
	return x.val, true
}

// get returns what is stored, or loads and stores it. Errors are not stored.
func (c *cache[K, V]) get(k K, load func() (V, error)) (V, error) {
	if v, ok := c.peek(k); ok {
		return v, nil
	}
	c.mu.Lock()
	drops := c.drops
	c.mu.Unlock()
	v, err := load()
	if err != nil {
		return v, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if drops == c.drops { // else v may be from before a change
		c.store(k, v)
	}
	return v, nil
}

func (c *cache[K, V]) put(k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store(k, v)
}

func (c *cache[K, V]) store(k K, v V) {
	n := 1
	if c.size != nil {
		n = c.size(v)
	}
	if n > c.max {
		return
	}
	c.remove(k)
	for c.total+n > c.max { // values all live equally long, so the first to expire is the oldest
		var oldest K
		var until time.Time
		for k, x := range c.items {
			if until.IsZero() || x.until.Before(until) {
				oldest, until = k, x.until
			}
		}
		c.remove(oldest)
	}
	if c.items == nil {
		c.items = map[K]cached[V]{}
	}
	c.items[k] = cached[V]{v, n, time.Now().Add(c.ttl)}
	c.total += n
}

func (c *cache[K, V]) remove(k K) {
	c.total -= c.items[k].size
	delete(c.items, k)
}

// drop forgets the values whose key matches, including any being loaded.
func (c *cache[K, V]) drop(match func(K) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drops++
	for k := range c.items {
		if match(k) {
			c.remove(k)
		}
	}
}

func (c *cache[K, V]) clear() { c.drop(func(K) bool { return true }) }
