package cache

import (
	"sync"
	"time"
)

// ttlCache is a small shared cache for the per-request endpoints (home / coin
// detail / klines) so they serve all users from ONE upstream fetch instead of
// hitting the exchange on every request — essential before going public, or the
// machine IP gets rate-limit-banned by Binance.
//
// It provides two guarantees:
//   - singleflight: N concurrent requests for the same key trigger ONE fetch
//     (the rest wait and share the result).
//   - stale-on-error: if the upstream fails (e.g. an IP ban), the last good
//     value is served instead of an error.
type ttlCache struct {
	ttl   time.Duration
	mu    sync.Mutex
	items map[string]*ttlItem
	keep  time.Duration // 超過這麼久沒人要的鍵就丟掉(過期值在這之前仍留著當「上游失敗時的備援」)
	swept time.Time
}

const ttlCacheKeep = 30 * time.Minute

type ttlItem struct {
	mu   sync.Mutex // per-key lock: serialises fetches for the same key
	data any
	exp  time.Time
	have bool
	used time.Time // 最後一次被要求的時間(由 ttlCache.mu 保護)
}

func newTTLCache(ttl time.Duration) *ttlCache {
	return &ttlCache{ttl: ttl, items: map[string]*ttlItem{}, keep: ttl + ttlCacheKeep, swept: time.Now()}
}

// sweepLocked 每分鐘最多掃一次,丟掉太久沒人要的鍵。以前過期的值永遠不刪,鍵裡帶時間的快取
// 會一直長大到記憶體用光。呼叫時持有 c.mu。
func (c *ttlCache) sweepLocked(now time.Time) {
	if now.Sub(c.swept) < min(time.Minute, c.keep) {
		return
	}
	c.swept = now
	for k, it := range c.items {
		if now.Sub(it.used) > c.keep {
			delete(c.items, k)
		}
	}
}

// clear drops every cached value (used after an admin edit so the next read is fresh).
func (c *ttlCache) clear() {
	c.mu.Lock()
	c.items = map[string]*ttlItem{}
	c.mu.Unlock()
}

// get returns the cached value for key if fresh, else calls fetch once (other
// callers for the same key block until it returns, then share the result).
func (c *ttlCache) get(key string, fetch func() (any, error)) (any, error) {
	now := time.Now()
	c.mu.Lock()
	c.sweepLocked(now)
	it := c.items[key]
	if it == nil {
		it = &ttlItem{}
		c.items[key] = it
	}
	it.used = now
	c.mu.Unlock()

	it.mu.Lock()
	defer it.mu.Unlock()
	if it.have && time.Now().Before(it.exp) {
		return it.data, nil
	}
	data, err := fetch()
	if err != nil {
		if it.have {
			return it.data, nil // serve stale rather than fail
		}
		return nil, err
	}
	it.data, it.exp, it.have = data, time.Now().Add(c.ttl), true
	return data, nil
}
