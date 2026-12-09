// MIT License

// Copyright (c) 2021 Tree Xie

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

	"github.com/andybalholm/brotli"
	"github.com/vicanso/elton/v2"
)

const (
	// BrEncoding br encoding
	maxBrQuality     = 11
	defaultBrQuality = 6
)

var brotliWriterPools [maxBrQuality + 1]sync.Pool

type pooledBrotliReader struct {
	br bytes.Reader
	r  *brotli.Reader
}

var brotliReaderPool = sync.Pool{
	New: func() any {
		return &pooledBrotliReader{
			r: brotli.NewReader(nil),
		}
	},
}

func normalizeBrotliLevel(level int) int {
	if level < 0 {
		return 0
	}
	if level > maxBrQuality {
		return maxBrQuality
	}
	return level
}

func acquireBrotliWriter(dst io.Writer, level int) *brotli.Writer {
	lvl := normalizeBrotliLevel(level)
	pool := &brotliWriterPools[lvl]
	if v := pool.Get(); v != nil {
		w := v.(*brotli.Writer)
		w.Reset(dst)
		return w
	}
	return brotli.NewWriterLevel(dst, lvl)
}

func releaseBrotliWriter(w *brotli.Writer, level int) {
	if w == nil {
		return
	}
	lvl := normalizeBrotliLevel(level)
	w.Reset(io.Discard)
	brotliWriterPools[lvl].Put(w)
}

type (
	// BrCompressor brotli compress
	BrCompressor struct {
		Level     int
		MinLength int
	}
)

// NewBrCompressor returns a new brotli compressor
func NewBrCompressor() *BrCompressor {
	return &BrCompressor{}
}

func (b *BrCompressor) getLevel() int {
	level := b.Level
	if level <= 0 {
		level = defaultBrQuality
	}
	return min(level, maxBrQuality)
}

func (b *BrCompressor) getMinLength() int {
	if b.MinLength == 0 {
		return DefaultCompressMinLength
	}
	return b.MinLength
}

// Accept check accept econding
func (b *BrCompressor) Accept(c *elton.Context, bodySize int) (acceptable bool, encoding string) {
	// 如果数据少于最低压缩长度，则不压缩
	if bodySize >= 0 && bodySize < b.getMinLength() {
		return
	}
	return AcceptEncoding(c, elton.Br)
}

// BrotliCompress compress data by brotli
func BrotliCompress(buf []byte, level int) (*bytes.Buffer, error) {
	buffer := bytes.NewBuffer(make([]byte, 0, max(128, len(buf)/2)))
	w := acquireBrotliWriter(buffer, level)
	_, err := w.Write(buf)
	if err != nil {
		releaseBrotliWriter(w, level)
		return nil, err
	}
	// 直接调用close触发数据的flush
	err = w.Close()
	releaseBrotliWriter(w, level)
	if err != nil {
		return nil, err
	}
	return buffer, nil
}

// BrotliDecompress decompress data of brotli
func BrotliDecompress(buf []byte) (*bytes.Buffer, error) {
	p := brotliReaderPool.Get().(*pooledBrotliReader)
	p.br.Reset(buf)
	if err := p.r.Reset(&p.br); err != nil {
		p.br.Reset(nil)
		brotliReaderPool.Put(p)
		return nil, err
	}
	out := bytes.NewBuffer(make([]byte, 0, max(256, len(buf)*2)))
	_, err := out.ReadFrom(p.r)
	p.br.Reset(nil)
	brotliReaderPool.Put(p)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Compress brotli compress
func (b *BrCompressor) Compress(buf []byte, levels ...int) (*bytes.Buffer, error) {
	level := b.getLevel()
	if len(levels) != 0 && levels[0] != IgnoreCompression {
		level = levels[0]
	}
	return BrotliCompress(buf, level)
}

// Pipe brotli pipe
func (b *BrCompressor) Pipe(c *elton.Context) (err error) {
	level := b.getLevel()
	w := acquireBrotliWriter(c.Response, level)

	defer func() {
		_ = w.Close()
		releaseBrotliWriter(w, level)
	}()
	return pipeBodyToWriter(c, w)
}
