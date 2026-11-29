package database

import (
	"encoding/json"
	"time"

	"github.com/bradfitz/gomemcache/memcache"
)

// Cache is nil when MEMCACHED_ADDR is unset, and every cache call is then a
// no-op. Memcached only sits in front of reads: a miss falls back to SQLite,
// so a dead server costs speed, not data.
var Cache *memcache.Client

func InitCache(addr string) {
	if addr == "" {
		return
	}
	Cache = memcache.New(addr)
	Cache.Timeout = 500 * time.Millisecond
}

// remember stores a row under key for a day. Failures are silent on purpose:
// the row is already in SQLite, so a cache outage only costs speed.
func remember(key string, value any) {
	if Cache == nil {
		return
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return
	}
	_ = Cache.Set(&memcache.Item{Key: key, Value: raw, Expiration: 24 * 60 * 60})
}

func recall(key string, dest any) bool {
	if Cache == nil {
		return false
	}
	item, err := Cache.Get(key)
	if err != nil {
		return false
	}
	return json.Unmarshal(item.Value, dest) == nil
}

func userKeys(jid, lid string) []string {
	keys := make([]string, 0, 2)
	if jid != "" {
		keys = append(keys, "user:jid:"+jid)
	}
	if lid != "" {
		keys = append(keys, "user:lid:"+lid)
	}
	return keys
}

func groupKeys(jid, lid string) []string {
	keys := make([]string, 0, 2)
	if jid != "" {
		keys = append(keys, "group:jid:"+jid)
	}
	if lid != "" {
		keys = append(keys, "group:lid:"+lid)
	}
	return keys
}
