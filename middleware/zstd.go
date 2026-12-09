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
	"bytes"
	"io"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/vicanso/elton/v2"
)

var (
	zstdBlockEncMu sync.Mutex
	zstdBlockEncs  = make(map[zstd.EncoderLevel]*zstd.Encoder, 4)

	zstdBlockDecOnce sync.Once
	zstdBlockDec     *zstd.Decoder
	zstdBlockDecErr  error

	zstdStreamPoolsMu sync.Mutex
	zstdStreamPools   = make(map[zstd.EncoderLevel]*sync.Pool, 4)
)

func getZstdBlockEncoder(level zstd.EncoderLevel) (*zstd.Encoder, error) {
	zstdBlockEncMu.Lock()
	enc := zstdBlockEncs[level]
	if enc != nil {
		zstdBlockEncMu.Unlock()
		return enc, nil
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level))
	if err != nil {
		zstdBlockEncMu.Unlock()
		return nil, err
	}
	zstdBlockEncs[level] = enc
	zstdBlockEncMu.Unlock()
	return enc, nil
}

func getZstdBlockDecoder() (*zstd.Decoder, error) {
	zstdBlockDecOnce.Do(func() {
		zstdBlockDec, zstdBlockDecErr = zstd.NewReader(nil)
	})
	return zstdBlockDec, zstdBlockDecErr
}

func getZstdStreamPool(level zstd.EncoderLevel) *sync.Pool {
	zstdStreamPoolsMu.Lock()
	pool := zstdStreamPools[level]
	if pool == nil {
		pool = &sync.Pool{}
		zstdStreamPools[level] = pool
	}
	zstdStreamPoolsMu.Unlock()
	return pool
}

func acquireZstdStreamWriter(dst io.Writer, level zstd.EncoderLevel) (*zstd.Encoder, error) {
	pool := getZstdStreamPool(level)
	if v := pool.Get(); v != nil {
		enc := v.(*zstd.Encoder)
		enc.Reset(dst)
		return enc, nil
	}
	return zstd.NewWriter(dst, zstd.WithEncoderLevel(level))
}

func releaseZstdStreamWriter(enc *zstd.Encoder, level zstd.EncoderLevel) {
	if enc == nil {
		return
	}
	enc.Reset(io.Discard)
	getZstdStreamPool(level).Put(enc)
}

type (
	// ZstdCompressor zstd compress
	ZstdCompressor struct {
		Level     int
		MinLength int
	}
)

// NewZstdCompressor returns a new zstd compressor
func NewZstdCompressor() *ZstdCompressor {
	return &ZstdCompressor{}
}

// Accept accept zstd encoding
func (z *ZstdCompressor) Accept(c *elton.Context, bodySize int) (bool, string) {

	// 如果数据少于最低压缩长度，则不压缩（因为reader中的bodySize会设置为1，因此需要判断>=0）
	if bodySize >= 0 && bodySize < z.getMinLength() {
		return false, ""
	}
	return AcceptEncoding(c, elton.Zstd)
}

func (z *ZstdCompressor) getLevel() int {
	level := z.Level
	if level <= 0 {
		level = int(zstd.SpeedBetterCompression)
	}
	return min(level, int(zstd.SpeedBestCompression))
}

func (z *ZstdCompressor) getMinLength() int {
	if z.MinLength == 0 {
		return DefaultCompressMinLength
	}
	return z.MinLength
}

// Compress compress data by zstd
func (z *ZstdCompressor) Compress(buf []byte, levels ...int) (*bytes.Buffer, error) {
	level := z.getLevel()
	if len(levels) != 0 && levels[0] != IgnoreCompression {
		level = levels[0]
	}
	return ZstdCompress(buf, level)
}

// Pipe compress by pipe
func (z *ZstdCompressor) Pipe(c *elton.Context) error {
	level := zstd.EncoderLevel(z.getLevel())
	enc, err := acquireZstdStreamWriter(c.Response, level)
	if err != nil {
		return err
	}

	err = pipeBodyToWriter(c, enc)
	closeErr := enc.Close()
	releaseZstdStreamWriter(enc, level)
	if err != nil {
		return err
	}
	return closeErr
}

// ZstdCompress compress data by zstd
func ZstdCompress(buf []byte, level int) (*bytes.Buffer, error) {
	encoder, err := getZstdBlockEncoder(zstd.EncoderLevel(level))
	if err != nil {
		return nil, err
	}
	dst := encoder.EncodeAll(buf, make([]byte, 0, len(buf)))
	return bytes.NewBuffer(dst), nil
}

// ZstdDecompress decompress data of zstd
func ZstdDecompress(buf []byte) (*bytes.Buffer, error) {
	dec, err := getZstdBlockDecoder()
	if err != nil {
		return nil, err
	}
	out, err := dec.DecodeAll(buf, nil)
	if err != nil {
		return nil, err
	}
	return bytes.NewBuffer(out), nil
}
