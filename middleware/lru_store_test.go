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
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestLRUStore(t *testing.T) {
	assert := assert.New(t)

	store := NewLRUStore(128)

	ctx := context.Background()
	key1 := "1"
	buf, _ := store.Get(ctx, key1)
	assert.Empty(buf)

	_ = store.Set(ctx, key1, []byte("Hello world!"), time.Second)
	buf, _ = store.Get(ctx, key1)
	assert.Equal([]byte("Hello world!"), buf)

	time.Sleep(2 * time.Second)
	buf, _ = store.Get(ctx, key1)
	assert.Empty(buf)
}

func TestPeekLRUStore(t *testing.T) {
	assert := assert.New(t)
	store := NewPeekLRUStore(0) // size<=0 走默认容量
	assert.NotNil(store)
	assert.True(store.usePeek)

	ctx := context.Background()
	_ = store.Set(ctx, "k", []byte("v"), time.Minute)
	buf, err := store.Get(ctx, "k")
	assert.Nil(err)
	assert.Equal([]byte("v"), buf)

	// 不存在
	buf, err = store.Get(ctx, "missing")
	assert.Nil(err)
	assert.Empty(buf)
}

func TestLRUStoreMaxBytesAndConcurrent(t *testing.T) {
	assert := assert.New(t)
	ctx := context.Background()

	// Entry size = len(data) + 4 (expiredByteSize)
	store := NewLRUStoreWithConfig(LRUStoreConfig{
		MaxEntries: 100,
		MaxBytes:   40,
		UsePeek:    true,
	})

	// Entry > MaxBytes must be skipped without adding to store
	assert.Nil(store.Set(ctx, "too-big", make([]byte, 37), time.Minute))
	assert.Equal(0, store.Len())
	assert.Equal(int64(0), store.Bytes())

	// Add two 16-byte entries (each stored as 20 bytes -> total 40 bytes)
	assert.Nil(store.Set(ctx, "k1", make([]byte, 16), time.Minute))
	assert.Nil(store.Set(ctx, "k2", make([]byte, 16), time.Minute))
	assert.Equal(2, store.Len())
	assert.Equal(int64(40), store.Bytes())

	// Overwrite k1 with 8-byte payload (12 bytes stored): updates currBytes cleanly
	assert.Nil(store.Set(ctx, "k1", make([]byte, 8), time.Minute))
	assert.Equal(2, store.Len())
	assert.Equal(int64(32), store.Bytes())

	// Add k3 (20 bytes -> 52 > 40): oldest ("k2") evicted, leaving k1 (12) + k3 (20) = 32
	assert.Nil(store.Set(ctx, "k3", make([]byte, 16), time.Minute))
	assert.Equal(2, store.Len())
	assert.Equal(int64(32), store.Bytes())
	gotK2, err := store.Get(ctx, "k2")
	assert.Nil(err)
	assert.Nil(gotK2)

	// Concurrent Get/Set under -race
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := []byte(fmt.Sprintf("val-%d", id))
			for i := 0; i < 40; i++ {
				k := fmt.Sprintf("key-%d", (id+i)%5)
				_ = store.Set(ctx, k, payload, time.Minute)
				_, _ = store.Get(ctx, k)
			}
		}(g)
	}
	wg.Wait()
	assert.LessOrEqual(store.Bytes(), int64(40))
}

func BenchmarkLRUStore(b *testing.B) {
	store := NewLRUStore(128)
	ctx := context.Background()
	for i := 0; i < b.N; i++ {
		_ = store.Set(ctx, "key", []byte("Hello world!"), time.Second)
		_, _ = store.Get(ctx, "key")
	}
}
