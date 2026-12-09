// MIT License

// Copyright (c) 2023 Tree Xie

// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:

// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.
package middleware

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
)

var _ CacheStore = (*LRUStore)(nil)

// LRUStoreConfig configures an LRUStore with optional max entries and byte budget.
type LRUStoreConfig struct {
	MaxEntries int
	MaxBytes   int64
	UsePeek    bool
}

type LRUStore struct {
	usePeek   bool
	maxBytes  int64
	mu        sync.Mutex
	currBytes atomic.Int64
	store     *lru.Cache[string, []byte]
}

// 存储布局为 [过期时间戳(4字节,大端,单位秒)][payload]，
// 过期判断使用墙上时钟，读取到过期数据返回nil（不主动删除，由lru淘汰）
const expiredByteSize = 4

func nowSeconds() uint32 {
	return uint32(time.Now().Unix())
}

// Len returns the number of entries currently stored.
func (s *LRUStore) Len() int {
	return s.store.Len()
}

// Bytes returns the total tracked bytes when MaxBytes is configured.
func (s *LRUStore) Bytes() int64 {
	return s.currBytes.Load()
}

func (s *LRUStore) Get(ctx context.Context, key string) ([]byte, error) {
	var value []byte
	var ok bool
	// 使用peek更高性能
	if s.usePeek {
		value, ok = s.store.Peek(key)
	} else {
		value, ok = s.store.Get(key)
	}
	if !ok || len(value) < expiredByteSize {
		return nil, nil
	}
	expired := binary.BigEndian.Uint32(value)
	if nowSeconds() > expired {
		return nil, nil
	}
	return value[expiredByteSize:], nil
}

func (s *LRUStore) Set(ctx context.Context, key string, data []byte, ttl time.Duration) error {
	entrySize := int64(len(data) + expiredByteSize)
	if s.maxBytes > 0 && entrySize > s.maxBytes {
		return nil
	}
	buf := make([]byte, len(data)+expiredByteSize)
	expired := nowSeconds() + uint32(ttl/time.Second)
	binary.BigEndian.PutUint32(buf, expired)
	copy(buf[expiredByteSize:], data)
	if s.maxBytes > 0 {
		s.mu.Lock()
		if old, exists := s.store.Peek(key); exists {
			s.currBytes.Add(-int64(len(old)))
		}
		s.currBytes.Add(int64(len(buf)))
		s.store.Add(key, buf)
		for s.currBytes.Load() > s.maxBytes {
			if _, _, ok := s.store.RemoveOldest(); !ok {
				break
			}
		}
		s.mu.Unlock()
		return nil
	}
	s.store.Add(key, buf)
	return nil
}

// NewLRUStoreWithConfig creates an LRUStore with entry and optional byte capacity limits.
func NewLRUStoreWithConfig(cfg LRUStoreConfig) *LRUStore {
	size := cfg.MaxEntries
	if size <= 0 {
		size = 128
	}
	ls := &LRUStore{
		usePeek:  cfg.UsePeek,
		maxBytes: cfg.MaxBytes,
	}
	if cfg.MaxBytes > 0 {
		s, _ := lru.NewWithEvict(size, func(_ string, value []byte) {
			ls.currBytes.Add(-int64(len(value)))
		})
		ls.store = s
	} else {
		s, _ := lru.New[string, []byte](size)
		ls.store = s
	}
	return ls
}

func newLRUStore(size int, usePeek bool) *LRUStore {
	return NewLRUStoreWithConfig(LRUStoreConfig{
		MaxEntries: size,
		UsePeek:    usePeek,
	})
}

// NewPeekLRUStore creates a lru store use peek
func NewPeekLRUStore(size int) *LRUStore {
	return newLRUStore(size, true)
}

// NewLRUStore creates a lru store
func NewLRUStore(size int) *LRUStore {
	return newLRUStore(size, false)
}
