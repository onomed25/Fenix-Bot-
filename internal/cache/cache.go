package cache

import (
	"EverythingSuckz/fsb/internal/types"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	numShards         = 16
	maxEntriesPerShard = 1024 // 16 * 1024 = 16,384 cached file metadata entries max
)

var (
	ErrNotFound = errors.New("cache entry not found")
	cache       *Cache
)

type cacheEntry struct {
	file      types.File
	expiresAt int64 // unix nano; 0 means no expiration
}

type cacheShard struct {
	mu    sync.RWMutex
	items map[string]cacheEntry
}

type Cache struct {
	shards [numShards]cacheShard
	log    *zap.Logger
}

func InitCache(log *zap.Logger) {
	if log == nil {
		log = zap.NewNop()
	}
	log = log.Named("cache")
	defer log.Info("Initialized")

	c := &Cache{log: log}
	for i := range c.shards {
		c.shards[i].items = make(map[string]cacheEntry, 64)
	}
	cache = c
}

func GetCache() *Cache {
	return cache
}

func shardIndex(key string) int {
	var h uint32 = 2166136261
	for i := 0; i < len(key); i++ {
		h ^= uint32(key[i])
		h *= 16777619
	}
	return int(h & (numShards - 1))
}

func (c *Cache) Get(key string, value *types.File) error {
	if c == nil || value == nil {
		return ErrNotFound
	}
	s := &c.shards[shardIndex(key)]
	s.mu.RLock()
	entry, ok := s.items[key]
	s.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	if entry.expiresAt > 0 && time.Now().UnixNano() > entry.expiresAt {
		s.mu.Lock()
		if cur, exists := s.items[key]; exists && cur.expiresAt > 0 && time.Now().UnixNano() > cur.expiresAt {
			delete(s.items, key)
		}
		s.mu.Unlock()
		return ErrNotFound
	}
	*value = entry.file
	return nil
}

func (c *Cache) Set(key string, value *types.File, expireSeconds int) error {
	if c == nil || value == nil {
		return nil
	}
	var expiresAt int64
	if expireSeconds > 0 {
		expiresAt = time.Now().Add(time.Duration(expireSeconds) * time.Second).UnixNano()
	}

	s := &c.shards[shardIndex(key)]
	s.mu.Lock()
	if len(s.items) >= maxEntriesPerShard {
		now := time.Now().UnixNano()
		for k, v := range s.items {
			if v.expiresAt > 0 && now > v.expiresAt {
				delete(s.items, k)
			}
		}
		// If still full after pruning expired entries, evict one arbitrary key.
		if len(s.items) >= maxEntriesPerShard {
			for k := range s.items {
				delete(s.items, k)
				break
			}
		}
	}
	s.items[key] = cacheEntry{
		file:      *value,
		expiresAt: expiresAt,
	}
	s.mu.Unlock()
	return nil
}

func (c *Cache) Delete(key string) error {
	if c == nil {
		return nil
	}
	s := &c.shards[shardIndex(key)]
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
	return nil
}
