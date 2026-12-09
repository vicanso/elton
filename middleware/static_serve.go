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
	"embed"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vicanso/elton/v2"
	"github.com/vicanso/hes"
)

type (
	// StaticFile static file
	StaticFile interface {
		Exists(string) bool
		Get(string) ([]byte, error)
		Stat(string) os.FileInfo
		// NewReader 返回文件的reader，reader由框架负责关闭：
		// 正常流式输出时经Pipe关闭；未被输出（出错或被BodyBuffer覆盖）
		// 时由框架兜底关闭。内存型实现可用io.NopCloser包装
		NewReader(string) (io.ReadCloser, error)
	}
	// StaticServeConfig static serve config
	StaticServeConfig struct {
		// 静态文件目录
		Path string
		// http cache control max age
		MaxAge time.Duration
		// http cache control s-maxage
		SMaxAge time.Duration
		// http cache control immutable
		Immutable bool
		// http response header
		Header map[string]string
		// 禁止query string（因为有时静态文件为CDN回源，避免生成各种重复的缓存）
		DenyQueryString bool
		// 是否禁止文件路径以.开头（因为这些文件有可能包括重要信息）
		DenyDot bool
		// 是否使用strong eTag
		EnableStrongETag bool
		// 禁止生成ETag
		DisableETag bool
		// 禁止生成 last-modifed
		DisableLastModified bool
		// 如果404，是否调用next执行后续的中间件（默认为不执行，返回404错误）
		NotFoundNext bool
		// 符合该正则则设置为no cache
		NoCacheRegexp *regexp.Regexp
		// 响应前的处理(只针对读取到buffer的文件)
		BeforeResponse func(string, []byte) ([]byte, error)
		// 目录默认文件
		IndexFile string
		// 当请求文件不存在时回退提供的默认文件（如 SPA History 模式下的 "index.html"）
		FallbackFile string
		Skipper      elton.Skipper
	}
	// FS file system
	FS struct {
	}
	EmbedFS struct {
		fs embed.FS
	}
)

var _ StaticFile = (*EmbedFS)(nil)
var _ StaticFile = (*FS)(nil)

type EncodingFsSelector func(*elton.Context) (string, StaticFile)

const (
	// ErrStaticServeCategory static serve error category
	ErrStaticServeCategory = "elton-static-serve"
)

var (
	// ErrStaticServeNotAllowQueryString not all query string
	ErrStaticServeNotAllowQueryString = getStaticServeError("static serve not allow query string", http.StatusBadRequest)
	// ErrStaticServeFsIsNil static fs is nil
	ErrStaticServeFsIsNil = getStaticServeError("static fs is nil", http.StatusBadRequest)
	// ErrStaticServeNotFound static file not found
	ErrStaticServeNotFound = getStaticServeError("static file not found", http.StatusNotFound)
	// ErrStaticServeOutOfPath file out of path
	ErrStaticServeOutOfPath = getStaticServeError("out of path", http.StatusBadRequest)
	// ErrStaticServeNotAllowAccessDot file include dot
	ErrStaticServeNotAllowAccessDot = getStaticServeError("static server not allow with dot", http.StatusBadRequest)
)

// Exists check the file exists
func (fs *FS) Exists(file string) bool {
	if _, err := os.Stat(file); os.IsNotExist(err) {
		return false
	}
	return true
}

// Stat get stat of file
func (fs *FS) Stat(file string) os.FileInfo {
	info, _ := os.Stat(file)
	return info
}

// Get get the file's content
func (fs *FS) Get(file string) ([]byte, error) {
	return os.ReadFile(file)
}

// NewReader new a reader for file
func (fs *FS) NewReader(file string) (io.ReadCloser, error) {
	return os.Open(file)
}

func (fs *EmbedFS) Exists(file string) bool {
	f, err := fs.fs.Open(file)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func (fs *EmbedFS) Stat(file string) os.FileInfo {
	return nil
}

func (fs *EmbedFS) Get(file string) ([]byte, error) {
	return fs.fs.ReadFile(file)
}

func (fs *EmbedFS) NewReader(file string) (io.ReadCloser, error) {
	return fs.fs.Open(file)
}

// getStaticServeError 获取static serve的出错
func getStaticServeError(message string, statusCode int) *hes.Error {
	return &hes.Error{
		StatusCode: statusCode,
		Message:    message,
		Category:   ErrStaticServeCategory,
	}
}

// NewFSStaticServe returns a new default static server middleware using FS
func NewFSStaticServe(config StaticServeConfig) elton.Handler {
	return NewStaticServe(&FS{}, config)
}

// NewEmbedStaticServe returns a new static server middleware using embed.FS
func NewEmbedStaticServe(fs embed.FS, config StaticServeConfig) elton.Handler {
	return NewStaticServe(&EmbedFS{fs: fs}, config)
}

func toSeconds(d time.Duration) string {
	return strconv.Itoa(int(d.Seconds()))
}

func hasDotPathSegment(p string) bool {
	rest := p
	sep := string(filepath.Separator)
	for rest != "" {
		seg, after, found := strings.Cut(rest, sep)
		if seg != "" && seg[0] == '.' {
			return true
		}
		if !found {
			break
		}
		rest = after
	}
	return false
}

// parseByteRange parses a single RFC 9110 byte range ("bytes=start-end", "bytes=start-", "bytes=-suffix").
// Multi-ranges (with ',') return ignore=true so callers serve the full 200 representation.
func parseByteRange(rangeHeader string, totalSize int64) (start, end int64, ok, unsatisfiable, ignore bool) {
	spec, found := strings.CutPrefix(strings.TrimSpace(rangeHeader), "bytes=")
	if !found || spec == "" || strings.ContainsRune(spec, ',') {
		return 0, 0, false, false, true
	}
	startStr, endStr, hasDash := strings.Cut(strings.TrimSpace(spec), "-")
	if !hasDash {
		return 0, 0, false, false, true
	}
	startStr = strings.TrimSpace(startStr)
	endStr = strings.TrimSpace(endStr)
	if startStr == "" && endStr == "" {
		return 0, 0, false, false, true
	}
	if totalSize <= 0 {
		return 0, 0, false, true, false
	}
	// Suffix range: -N
	if startStr == "" {
		suffixLen, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffixLen < 0 {
			return 0, 0, false, false, true
		}
		if suffixLen == 0 {
			return 0, 0, false, true, false
		}
		if suffixLen > totalSize {
			suffixLen = totalSize
		}
		return totalSize - suffixLen, totalSize - 1, true, false, false
	}
	s, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || s < 0 {
		return 0, 0, false, false, true
	}
	// Open-ended range: N-
	if endStr == "" {
		if s >= totalSize {
			return 0, 0, false, true, false
		}
		return s, totalSize - 1, true, false, false
	}
	e, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || e < 0 || s > e {
		return 0, 0, false, false, true
	}
	if s >= totalSize {
		return 0, 0, false, true, false
	}
	if e >= totalSize {
		e = totalSize - 1
	}
	return s, e, true, false, false
}

type limitedReadCloser struct {
	io.Reader
	io.Closer
}

func formatContentRange(start, end, total int64) string {
	var buf [64]byte
	p := append(buf[:0], "bytes "...)
	p = strconv.AppendInt(p, start, 10)
	p = append(p, '-')
	p = strconv.AppendInt(p, end, 10)
	p = append(p, '/')
	p = strconv.AppendInt(p, total, 10)
	return string(p)
}

func formatWeakFileETag(size, modUnix int64) string {
	var buf [48]byte
	p := append(buf[:0], 'W', '/', '"')
	p = strconv.AppendInt(p, size, 16)
	p = append(p, '-')
	p = strconv.AppendInt(p, modUnix, 16)
	p = append(p, '"')
	return string(p)
}

func isWithinBasePath(basePath, target string) bool {
	if target == basePath {
		return true
	}
	if basePath == "" || basePath == "." {
		return target != ".." &&
			!strings.HasPrefix(target, ".."+string(filepath.Separator)) &&
			!filepath.IsAbs(target)
	}
	return strings.HasPrefix(target, basePath+string(filepath.Separator))
}

func matchIfRange(ifRange, etag string, fileInfo os.FileInfo) bool {
	ifRange = strings.TrimSpace(ifRange)
	if ifRange == "" {
		return true
	}
	// RFC 9110 §13.1.5: weak ETags cannot satisfy If-Range; ETag comparison must be strong.
	if strings.HasPrefix(ifRange, "W/") || strings.HasPrefix(ifRange, "w/") {
		return false
	}
	if strings.HasPrefix(ifRange, `"`) {
		return etag != "" && !strings.HasPrefix(etag, "W/") && ifRange == etag
	}
	if fileInfo == nil {
		return false
	}
	t, err := http.ParseTime(ifRange)
	if err != nil {
		t, err = time.Parse(time.RFC1123, ifRange)
		if err != nil {
			return false
		}
	}
	return t.UTC().Equal(fileInfo.ModTime().UTC().Truncate(time.Second))
}

func NewEncodingStaticServe(config StaticServeConfig, selector EncodingFsSelector) elton.Handler {
	cacheArr := []string{
		"public",
	}
	if config.MaxAge > 0 {
		cacheArr = append(cacheArr, "max-age="+toSeconds(config.MaxAge))
	}
	if config.SMaxAge > 0 {
		cacheArr = append(cacheArr, "s-maxage="+toSeconds(config.SMaxAge))
	}
	cacheControl := ""
	if len(cacheArr) > 1 {
		cacheControl = strings.Join(cacheArr, ", ")
	}
	if cacheControl != "" && config.Immutable {
		cacheControl += ", immutable"
	}
	skipper := getSkipper(config.Skipper)
	// convert different os file path
	basePath := filepath.Join(config.Path, "")
	var fallbackPath string
	if config.FallbackFile != "" {
		fallbackPath = filepath.Join(basePath, config.FallbackFile)
		if !isWithinBasePath(basePath, fallbackPath) {
			panic(ErrStaticServeOutOfPath)
		}
	}
	noCacheRegexp := config.NoCacheRegexp
	return func(c *elton.Context) error {
		if skipper(c) {
			return c.Next()
		}
		file := ""
		// 从第一个参数获取文件名
		if c.Params != nil && len(c.Params.Values) > 0 {
			file = c.Params.Values[0]
		}

		url := c.Request.URL

		if file == "" {
			file = url.Path
		}

		file = filepath.Join(config.Path, file)
		// 避免文件名有 .. 等导致最终文件路径越过配置的路径，
		// 按分隔符边界比较，避免同前缀的兄弟目录绕过（如 public 与 publicsecret）
		if file != basePath &&
			!strings.HasPrefix(file, basePath+string(filepath.Separator)) {
			return ErrStaticServeOutOfPath
		}

		// 检查文件（路径）是否包括.
		if config.DenyDot && hasDotPathSegment(file) {
			return ErrStaticServeNotAllowAccessDot
		}

		// 禁止 querystring
		if config.DenyQueryString && url.RawQuery != "" {
			return ErrStaticServeNotAllowQueryString
		}
		encoding, staticFile := selector(c)
		if staticFile == nil {
			return ErrStaticServeFsIsNil
		}
		// 如果有配置目录的index文件
		if config.IndexFile != "" {
			fileInfo := staticFile.Stat(file)
			if fileInfo != nil && fileInfo.IsDir() {
				file = filepath.Join(file, config.IndexFile)
			}
		}

		exists := staticFile.Exists(file)
		if !exists && fallbackPath != "" && file != fallbackPath && staticFile.Exists(fallbackPath) {
			file = fallbackPath
			exists = true
		}
		if !exists {
			if config.NotFoundNext {
				return c.Next()
			}
			return ErrStaticServeNotFound
		}

		c.SetContentTypeByExt(file)
		var fileBuf []byte
		// strong eTag需要读取文件内容计算eTag
		if !config.DisableETag && config.EnableStrongETag {
			buf, e := staticFile.Get(file)
			if e != nil {
				return wrapAsHesError(e, ErrStaticServeCategory)
			}
			fileBuf = buf
		}

		// 弱eTag、last-modified与range长度均依赖file info，只读取一次
		var fileInfo os.FileInfo
		if (!config.DisableETag && !config.EnableStrongETag) ||
			!config.DisableLastModified ||
			(encoding == "" && fileBuf == nil) {
			fileInfo = staticFile.Stat(file)
		}

		var currentETag string
		if !config.DisableETag {
			if config.EnableStrongETag {
				if eTag := genETag(fileBuf); eTag != "" {
					currentETag = eTag
					c.SetHeader(elton.HeaderETag, eTag)
				}
			} else if fileInfo != nil {
				currentETag = formatWeakFileETag(fileInfo.Size(), fileInfo.ModTime().Unix())
				c.SetHeader(elton.HeaderETag, currentETag)
			}
		}

		if !config.DisableLastModified && fileInfo != nil {
			lmd := fileInfo.ModTime().UTC().Format(time.RFC1123)
			c.SetHeader(elton.HeaderLastModified, lmd)
		}

		// 如果有设置before response
		if config.BeforeResponse != nil && fileBuf != nil {
			buf, err := config.BeforeResponse(file, fileBuf)
			if err != nil {
				return err
			}
			fileBuf = buf
		}
		// set content encoding
		if encoding != "" {
			c.SetHeader(elton.HeaderContentEncoding, encoding)
		}
		for k, v := range config.Header {
			c.AddHeader(k, v)
		}
		// not set cache control
		// or the file match no cache
		if cacheControl == "" ||
			(noCacheRegexp != nil && noCacheRegexp.MatchString(file)) {
			c.NoCache()
		} else {
			c.SetHeader(elton.HeaderCacheControl, cacheControl)
		}

		// 单段字节 Range 请求支持（仅非预压缩且为 GET/HEAD 且总长度已知）
		var totalSize int64 = -1
		if fileBuf != nil {
			totalSize = int64(len(fileBuf))
		} else if fileInfo != nil {
			totalSize = fileInfo.Size()
		}
		if encoding == "" && totalSize >= 0 {
			c.SetHeader("Accept-Ranges", "bytes")
			if rangeHdr := c.GetRequestHeader("Range"); rangeHdr != "" &&
				(c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) &&
				matchIfRange(c.GetRequestHeader("If-Range"), currentETag, fileInfo) {
				start, end, ok, unsatisfiable, ignore := parseByteRange(rangeHdr, totalSize)
				if unsatisfiable {
					c.SetHeader("Content-Range", "bytes */"+strconv.FormatInt(totalSize, 10))
					return getStaticServeError("range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
				}
				if ok && !ignore {
					rangeLen := end - start + 1
					if fileBuf != nil {
						c.SetHeader("Content-Range", formatContentRange(start, end, totalSize))
						c.StatusCode = http.StatusPartialContent
						c.BodyBuffer = bytes.NewBuffer(fileBuf[start : end+1])
						return c.Next()
					}
					r, e := staticFile.NewReader(file)
					if e != nil {
						return getStaticServeError(e.Error(), http.StatusBadRequest)
					}
					if rs, isSeeker := r.(io.ReadSeeker); isSeeker {
						if _, seekErr := rs.Seek(start, io.SeekStart); seekErr != nil {
							_ = r.Close()
							return getStaticServeError(seekErr.Error(), http.StatusBadRequest)
						}
						c.SetHeader("Content-Range", formatContentRange(start, end, totalSize))
						c.SetHeader(elton.HeaderContentLength, strconv.FormatInt(rangeLen, 10))
						c.StatusCode = http.StatusPartialContent
						c.Body = &limitedReadCloser{
							Reader: io.LimitReader(rs, rangeLen),
							Closer: r,
						}
						return c.Next()
					}
					// Non-seekable reader: fall through to serve full body as 200.
					c.StatusCode = http.StatusOK
					c.Body = r
					return c.Next()
				}
			}
		}

		if fileBuf != nil {
			c.StatusCode = http.StatusOK
			c.BodyBuffer = bytes.NewBuffer(fileBuf)
		} else {
			r, e := staticFile.NewReader(file)
			if e != nil {
				return getStaticServeError(e.Error(), http.StatusBadRequest)
			}
			c.StatusCode = http.StatusOK
			c.Body = r
		}
		return c.Next()
	}
}

// NewStaticServe returns a new static serve middleware, suggest to set the MaxAge and SMaxAge for cache control for better performance.
// It will return an error if DenyDot is true and filename is start with '.'.
// It will return an error if DenyQueryString is true and the query string is not empty.
func NewStaticServe(staticFile StaticFile, config StaticServeConfig) elton.Handler {
	return NewEncodingStaticServe(config, func(ctx *elton.Context) (string, StaticFile) {
		return "", staticFile
	})
}
