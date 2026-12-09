// MIT License

// Copyright (c) 2020 Tree Xie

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
	"compress/gzip"
	"io"
	"sync"

	"github.com/vicanso/elton/v2"
)

const gzipWriterPoolCount = gzip.BestCompression - gzip.HuffmanOnly + 1

var gzipWriterPools [gzipWriterPoolCount]sync.Pool

type pooledGzipReader struct {
	br bytes.Reader
	gr *gzip.Reader
}

var gzipReaderPool sync.Pool

func acquireGzipWriter(dst io.Writer, level int) (*gzip.Writer, error) {
	if level < gzip.HuffmanOnly || level > gzip.BestCompression {
		return gzip.NewWriterLevel(dst, level)
	}
	pool := &gzipWriterPools[level-gzip.HuffmanOnly]
	if v := pool.Get(); v != nil {
		w := v.(*gzip.Writer)
		w.Reset(dst)
		return w, nil
	}
	return gzip.NewWriterLevel(dst, level)
}

func releaseGzipWriter(w *gzip.Writer, level int) {
	if w == nil || level < gzip.HuffmanOnly || level > gzip.BestCompression {
		return
	}
	w.Reset(io.Discard)
	gzipWriterPools[level-gzip.HuffmanOnly].Put(w)
}

func acquireGzipReader(buf []byte) (*pooledGzipReader, error) {
	if v := gzipReaderPool.Get(); v != nil {
		p := v.(*pooledGzipReader)
		p.br.Reset(buf)
		if err := p.gr.Reset(&p.br); err != nil {
			p.br.Reset(nil)
			gzipReaderPool.Put(p)
			return nil, err
		}
		return p, nil
	}
	p := &pooledGzipReader{}
	p.br.Reset(buf)
	gr, err := gzip.NewReader(&p.br)
	if err != nil {
		return nil, err
	}
	p.gr = gr
	return p, nil
}

func releaseGzipReader(p *pooledGzipReader) {
	if p == nil {
		return
	}
	_ = p.gr.Close()
	p.br.Reset(nil)
	gzipReaderPool.Put(p)
}

type (
	// GzipCompressor gzip compress
	GzipCompressor struct {
		Level     int
		MinLength int
	}
)

// NewGzipCompressor returns a new gzip compressor
func NewGzipCompressor() *GzipCompressor {
	return &GzipCompressor{}
}

// Accept accept gzip encoding
func (g *GzipCompressor) Accept(c *elton.Context, bodySize int) (bool, string) {
	// 如果数据少于最低压缩长度，则不压缩（因为reader中的bodySize会设置为1，因此需要判断>=0）
	if bodySize >= 0 && bodySize < g.getMinLength() {
		return false, ""
	}
	return AcceptEncoding(c, elton.Gzip)
}

// GzipCompress compress data by gzip
func GzipCompress(buf []byte, level int) (*bytes.Buffer, error) {
	initCap := max(128, len(buf)/2)
	buffer := bytes.NewBuffer(make([]byte, 0, initCap))

	w, err := acquireGzipWriter(buffer, level)
	if err != nil {
		return nil, err
	}
	_, err = w.Write(buf)
	if err != nil {
		releaseGzipWriter(w, level)
		return nil, err
	}
	err = w.Close()
	releaseGzipWriter(w, level)
	if err != nil {
		return nil, err
	}
	return buffer, nil
}

// GzipDecompress decompress data of gzip
func GzipDecompress(buf []byte) (*bytes.Buffer, error) {
	p, err := acquireGzipReader(buf)
	if err != nil {
		return nil, err
	}
	out := bytes.NewBuffer(make([]byte, 0, max(256, len(buf)*2)))
	_, err = out.ReadFrom(p.gr)
	releaseGzipReader(p)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Compress compress data by gzip
func (g *GzipCompressor) Compress(buf []byte, levels ...int) (*bytes.Buffer, error) {
	level := g.getLevel()
	if len(levels) != 0 && levels[0] != IgnoreCompression {
		level = levels[0]
	}
	return GzipCompress(buf, level)
}

func (g *GzipCompressor) getLevel() int {
	level := g.Level
	if level <= 0 {
		level = gzip.DefaultCompression
	}
	return min(level, gzip.BestCompression)
}

func (g *GzipCompressor) getMinLength() int {
	if g.MinLength == 0 {
		return DefaultCompressMinLength
	}
	return g.MinLength
}

// Pipe compress by pipe
func (g *GzipCompressor) Pipe(c *elton.Context) error {
	level := g.getLevel()
	w, _ := acquireGzipWriter(c.Response, level)
	defer func() {
		_ = w.Close()
		releaseGzipWriter(w, level)
	}()
	return pipeBodyToWriter(c, w)
}
