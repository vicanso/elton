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
	"net/http/httptest"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/vicanso/elton/v2"
)

func TestNewCompressors(t *testing.T) {
	assert := assert.New(t)
	assert.NotNil(NewGzipCompressor())
	assert.NotNil(NewBrCompressor())
	assert.NotNil(NewZstdCompressor())
}

func TestCompressor(t *testing.T) {
	tests := []struct {
		compressor Compressor
		encoding   string
		uncompress func([]byte) ([]byte, error)
	}{
		{
			compressor: NewGzipCompressor(),
			encoding:   elton.Gzip,
			uncompress: func(b []byte) ([]byte, error) {
				buffer, err := GzipDecompress(b)
				if err != nil {
					return nil, err
				}
				return buffer.Bytes(), nil
			},
		},
		{
			compressor: NewBrCompressor(),
			encoding:   elton.Br,
			uncompress: func(b []byte) ([]byte, error) {
				buffer, err := BrotliDecompress(b)
				if err != nil {
					return nil, err
				}
				return buffer.Bytes(), nil
			},
		},
		{
			compressor: NewZstdCompressor(),
			encoding:   elton.Zstd,
			uncompress: func(b []byte) ([]byte, error) {
				buffer, err := ZstdDecompress(b)
				if err != nil {
					return nil, err
				}
				return buffer.Bytes(), nil
			},
		},
	}
	assert := assert.New(t)
	for _, tt := range tests {
		originalData := randomString(1024)
		req := httptest.NewRequest("GET", "/users/me", nil)
		req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
		c := elton.NewContext(nil, req)

		acceptable, encoding := tt.compressor.Accept(c, 0)
		assert.False(acceptable)
		assert.Empty(encoding)

		acceptable, encoding = tt.compressor.Accept(c, len(originalData))
		assert.True(acceptable)
		assert.Equal(tt.encoding, encoding)

		_, err := tt.compressor.Compress([]byte(originalData), 1)
		assert.Nil(err)
		buffer, err := tt.compressor.Compress([]byte(originalData), IgnoreCompression)
		assert.Nil(err)
		assert.Nil(err)

		uncompressBuf, _ := tt.uncompress(buffer.Bytes())
		assert.Equal([]byte(originalData), uncompressBuf)
	}
}

func TestCompressorPipe(t *testing.T) {
	assert := assert.New(t)
	tests := []struct {
		compressor Compressor
		encoding   string
		uncompress func(io.Reader) ([]byte, error)
	}{
		{
			compressor: NewGzipCompressor(),
			uncompress: func(r io.Reader) ([]byte, error) {
				gzipReader, err := gzip.NewReader(r)
				if err != nil {
					return nil, err
				}
				defer func() {
					_ = gzipReader.Close()
				}()
				return io.ReadAll(gzipReader)
			},
		},
		{
			compressor: NewBrCompressor(),
			uncompress: func(r io.Reader) ([]byte, error) {
				return io.ReadAll(brotli.NewReader(r))
			},
		},
		{
			compressor: NewZstdCompressor(),
			uncompress: func(r io.Reader) ([]byte, error) {
				zr, err := zstd.NewReader(r)
				if err != nil {
					return nil, err
				}
				defer zr.Close()
				return io.ReadAll(zr)
			},
		},
	}
	for _, tt := range tests {
		resp := httptest.NewRecorder()
		originalData := randomString(1024)
		c := elton.NewContext(resp, nil)

		c.Body = bytes.NewReader([]byte(originalData))

		err := tt.compressor.Pipe(c)
		assert.Nil(err)
		buf, _ := tt.uncompress(resp.Body)
		assert.Equal([]byte(originalData), buf)
	}

}

func TestCompressorGetLevel(t *testing.T) {
	assert := assert.New(t)
	g := GzipCompressor{
		Level: 1000,
	}
	assert.Equal(gzip.BestCompression, g.getLevel())
	g.Level = 0
	assert.Equal(gzip.DefaultCompression, g.getLevel())
	g.Level = 1
	assert.Equal(1, g.getLevel())

	br := BrCompressor{
		Level: 1000,
	}
	assert.Equal(maxBrQuality, br.getLevel())
	br.Level = 0
	assert.Equal(defaultBrQuality, br.getLevel())
	br.Level = 1
	assert.Equal(1, br.getLevel())

	z := ZstdCompressor{
		Level: 1000,
	}
	// 超过 SpeedBestCompression 时被截断
	assert.Equal(int(zstd.SpeedBestCompression), z.getLevel())
	z.Level = 0
	assert.Equal(int(zstd.SpeedBetterCompression), z.getLevel())
}

func TestCompressorGetMinLength(t *testing.T) {
	assert := assert.New(t)

	g := GzipCompressor{}
	assert.Equal(DefaultCompressMinLength, g.getMinLength())
	g.MinLength = 1
	assert.Equal(1, g.getMinLength())

	br := BrCompressor{}
	assert.Equal(DefaultCompressMinLength, br.getMinLength())
	br.MinLength = 1
	assert.Equal(1, br.getMinLength())

	z := ZstdCompressor{}
	assert.Equal(DefaultCompressMinLength, z.getMinLength())
	z.MinLength = 2
	assert.Equal(2, z.getMinLength())
}

type closeTrackReader struct {
	*bytes.Reader
	closed bool
}

func (r *closeTrackReader) Close() error {
	r.closed = true
	return nil
}

func TestCompressorEdgeAndErrorPaths(t *testing.T) {
	assert := assert.New(t)

	// Invalid gzip level
	_, err := GzipCompress([]byte("abc"), 99)
	assert.NotNil(err)
	releaseGzipWriter(nil, 6)
	releaseGzipWriter(nil, 99)
	releaseGzipReader(nil)

	// Corrupted gzip decompress (first creates pooled reader error, then corrupt body)
	_, err = GzipDecompress([]byte("bad-gzip"))
	assert.NotNil(err)
	validGzip, err := GzipCompress([]byte("hello world"), gzip.DefaultCompression)
	assert.Nil(err)
	_, err = GzipDecompress(validGzip.Bytes()[:len(validGzip.Bytes())-2])
	assert.NotNil(err)
	// Reuse pooled gzip reader with bad header
	_, err = GzipDecompress([]byte("bad-gzip-again"))
	assert.NotNil(err)

	// Brotli level clamping & corrupt decompress
	assert.Equal(0, normalizeBrotliLevel(-5))
	assert.Equal(maxBrQuality, normalizeBrotliLevel(99))
	releaseBrotliWriter(nil, 6)
	_, err = BrotliDecompress([]byte{0xff, 0xff, 0xff})
	assert.NotNil(err)

	// Zstd invalid level error, decompress error, and Pipe Closer + pool reuse
	_, err = ZstdCompress([]byte("abc"), 99)
	assert.NotNil(err)
	_, err = ZstdDecompress([]byte("invalid-zstd"))
	assert.NotNil(err)
	releaseZstdStreamWriter(nil, zstd.SpeedDefault)

	// Pipe with io.Closer for gzip, br, zstd + double zstd pipe for pool reuse
	for _, comp := range []Compressor{
		NewGzipCompressor(),
		NewBrCompressor(),
		NewZstdCompressor(),
		NewZstdCompressor(),
	} {
		resp := httptest.NewRecorder()
		c := elton.NewContext(resp, nil)
		tr := &closeTrackReader{Reader: bytes.NewReader([]byte(randomString(512)))}
		c.Body = tr
		assert.Nil(comp.Pipe(c))
		assert.True(tr.closed)
	}
}
