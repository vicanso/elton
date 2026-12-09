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
	"fmt"
	"math"
	"net/http"
	"net/textproto"
	"strings"
	"sync/atomic"
)

// 本文件实现http header的紧凑二进制编码，用于减少缓存中间件的存储空间。
//
// 单个header的编码格式（HTTPHeader）:
//   - 短头（名称在short header字典中）: [索引字节(1..127)][值]
//   - 非短头: [255][名称][":"][值]
//
// 多个值以 "\n" 连接为单个值段；多个header之间以字节0（headersJoinSep）连接为HTTPHeaders。
// 因此索引0保留作分隔符，短头索引从1开始，最多127个。
// 编码假定header的名称与值不含字节0与"\n"（Go的http库会拒绝此类非法值）。

// MaxShortHeader 短头索引的上限（不含），编码首字节小于该值表示短头索引
const MaxShortHeader = uint8(128)

// NoneMatchHeader 表示名称不在短头字典中的标记字节
const NoneMatchHeader = math.MaxUint8

const headerValueSep = ":"

// headersJoinSep headers拼接的分隔符
var headersJoinSep = []byte{0}

// shortHeaderIndexes 短头字典，使用atomic保证运行期调用SetShortHeaders的并发安全。
// 注意：短头索引会被持久化至缓存数据中，运行期修改字典会导致
// 旧缓存条目解码出错误的header名称，建议仅在启动期调用SetShortHeaders。
var shortHeaderIndexes atomic.Pointer[headerIndexes]
var DefaultShortHeaders = []string{
	"accept-charset",
	"accept-encoding",
	"accept-language",
	"accept-ranges",
	"accept",
	"access-control-allow-origin",
	"age",
	"allow",
	"authorization",
	"cache-control",
	"content-disposition",
	"content-encoding",
	"content-language",
	"content-length",
	"content-location",
	"content-range",
	"content-type",
	"cookie",
	"date",
	"etag",
	"expect",
	"expires",
	"from",
	"host",
	"if-match",
	"if-modified-since",
	"if-none-match",
	"if-range",
	"if-unmodified-since",
	"last-modified",
	"link",
	"location",
	"max-forwards",
	"proxy-authenticate",
	"proxy-authorization",
	"range",
	"referer",
	"refresh",
	"retry-after",
	"server",
	"set-cookie",
	"strict-transport-security",
	"transfer-encoding",
	"user-agent",
	"vary",
	"via",
	"www-authenticate",
}

func init() {
	SetShortHeaders(DefaultShortHeaders)
}

type headerIndexes struct {
	// 小写头名称
	values []string
	// 规范化的 HTTP 头名称（供 http.Header map 直接写入）
	canonical []string
	// 名称与索引对照
	indexes map[string]uint8
	// 最大值
	max int
}

// 获取http头的名称
func (h *headerIndexes) getName(index int) string {
	if index >= h.max {
		return ""
	}
	return h.values[index]
}

// 获取规范化的 http 头名称
func (h *headerIndexes) getCanonicalName(index int) string {
	if index >= h.max {
		return ""
	}
	return h.canonical[index]
}

// 根据值获取其对应的index（栈缓冲小写化避免分配）
func (h *headerIndexes) getIndex(name string) (uint8, bool) {
	if len(name) <= 64 {
		var buf [64]byte
		hasUpper := false
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= 'A' && c <= 'Z' {
				buf[i] = c + ('a' - 'A')
				hasUpper = true
			} else {
				buf[i] = c
			}
		}
		if !hasUpper {
			index, ok := h.indexes[name]
			return index, ok
		}
		index, ok := h.indexes[string(buf[:len(name)])]
		return index, ok
	}
	index, ok := h.indexes[strings.ToLower(name)]
	return index, ok
}

// SetShortHeaders sets the short header of http header
func SetShortHeaders(names []string) {
	if len(names) >= int(MaxShortHeader) {
		panic(fmt.Sprintf("the count of short header should be less than %d", int(MaxShortHeader)))
	}
	arr := make([]string, len(names)+1)
	canon := make([]string, len(names)+1)
	indexes := make(map[string]uint8, len(names))
	for i, name := range names {
		// 不使用0，0用于分隔使用
		index := i + 1
		value := strings.ToLower(strings.TrimSpace(name))
		arr[index] = value
		canon[index] = textproto.CanonicalMIMEHeaderKey(value)
		indexes[value] = uint8(index)
	}
	shortHeaderIndexes.Store(&headerIndexes{
		values:    arr,
		canonical: canon,
		indexes:   indexes,
		max:       len(arr),
	})
}

// http头，[type, data]
type HTTPHeader []byte

// http头列表，使用字节0分隔[HTTPHeader 0 HTTPHeader]
type HTTPHeaders []byte

// 转换header的值，多个值以\n分隔
func toValues(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	first := bytes.IndexByte(data, '\n')
	if first < 0 {
		return []string{string(data)}
	}
	count := 1 + bytes.Count(data[first+1:], []byte{'\n'}) + 1
	result := make([]string, 0, count)
	rest := data
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			result = append(result, string(rest))
			break
		}
		result = append(result, string(rest[:i]))
		rest = rest[i+1:]
	}
	return result
}

// Header converts bytes to http header(string:[]string)
func (h HTTPHeader) Header() (string, []string) {
	if len(h) == 0 {
		return "", nil
	}
	headerType := h[0]
	data := h[1:]
	if headerType < MaxShortHeader {
		name := shortHeaderIndexes.Load().getName(int(headerType))
		return name, toValues(data)
	}
	index := bytes.IndexByte(data, byte(headerValueSep[0]))
	if index < 0 {
		return "", nil
	}
	name := string(data[0:index])
	// 因为有分隔符，因此+1
	return name, toValues(data[index+1:])
}

func encodedValuesLen(values []string) int {
	if len(values) == 0 {
		return 0
	}
	n := len(values) - 1
	for _, v := range values {
		n += len(v)
	}
	return n
}

func writeEncodedHeader(dst []byte, name string, values []string, shortIdx uint8, isShort bool) int {
	pos := 0
	if isShort {
		dst[pos] = shortIdx
		pos++
	} else {
		dst[pos] = NoneMatchHeader
		pos++
		pos += copy(dst[pos:], name)
		dst[pos] = ':'
		pos++
	}
	for i, v := range values {
		if i > 0 {
			dst[pos] = '\n'
			pos++
		}
		pos += copy(dst[pos:], v)
	}
	return pos
}

// NewHTTPHeader new a http header
func NewHTTPHeader(name string, values []string) HTTPHeader {
	idxTbl := shortHeaderIndexes.Load()
	index, ok := idxTbl.getIndex(name)
	valLen := encodedValuesLen(values)
	total := 1 + valLen
	if !ok {
		total += len(name) + 1
	}
	buf := make(HTTPHeader, total)
	writeEncodedHeader(buf, name, values, index, ok)
	return buf
}

type headerEncodeItem struct {
	name     string
	values   []string
	shortIdx uint8
	isShort  bool
}

func shouldIgnoreHeader(name string, ignoreA, ignoreB []string, ignoreSet map[string]bool) bool {
	if ignoreSet != nil {
		return ignoreSet[strings.ToLower(name)]
	}
	for _, ig := range ignoreA {
		if strings.EqualFold(name, ig) {
			return true
		}
	}
	for _, ig := range ignoreB {
		if strings.EqualFold(name, ig) {
			return true
		}
	}
	return false
}

// NewHTTPHeaders new a http headers
func NewHTTPHeaders(header http.Header, ignoreHeaders ...string) HTTPHeaders {
	return newHTTPHeadersWithExtraIgnore(header, ignoreHeaders, nil)
}

func newHTTPHeadersWithExtraIgnore(header http.Header, ignoreA, ignoreB []string) HTTPHeaders {
	size := len(header)
	if size == 0 {
		return nil
	}
	var ignoreSet map[string]bool
	if len(ignoreA)+len(ignoreB) > 8 {
		ignoreSet = make(map[string]bool, len(ignoreA)+len(ignoreB))
		for _, name := range ignoreA {
			ignoreSet[strings.ToLower(name)] = true
		}
		for _, name := range ignoreB {
			ignoreSet[strings.ToLower(name)] = true
		}
	}

	var stackItems [16]headerEncodeItem
	items := stackItems[:0]
	if size > len(stackItems) {
		items = make([]headerEncodeItem, 0, size)
	}

	idxTbl := shortHeaderIndexes.Load()
	totalLen := 0
	for name, values := range header {
		if shouldIgnoreHeader(name, ignoreA, ignoreB, ignoreSet) {
			continue
		}
		shortIdx, isShort := idxTbl.getIndex(name)
		if len(items) > 0 {
			totalLen++ // zero separator
		}
		totalLen += 1 + encodedValuesLen(values)
		if !isShort {
			totalLen += len(name) + 1
		}
		items = append(items, headerEncodeItem{
			name:     name,
			values:   values,
			shortIdx: shortIdx,
			isShort:  isShort,
		})
	}
	if len(items) == 0 {
		return nil
	}
	buf := make(HTTPHeaders, totalLen)
	pos := 0
	for i, item := range items {
		if i > 0 {
			buf[pos] = 0
			pos++
		}
		pos += writeEncodedHeader(buf[pos:], item.name, item.values, item.shortIdx, item.isShort)
	}
	return buf
}

// Header convert to http.Header
func (hs HTTPHeaders) Header() http.Header {
	if len(hs) == 0 {
		return make(http.Header)
	}
	estCount := 1 + bytes.Count(hs, headersJoinSep)
	h := make(http.Header, estCount)
	valsSlab := make([]string, estCount)
	slabIdx := 0
	hs.decodeEach(func(canonName string, valData []byte) {
		if bytes.IndexByte(valData, '\n') < 0 {
			v := string(valData)
			if existing := h[canonName]; existing != nil {
				h[canonName] = append(existing, v)
				return
			}
			if slabIdx < len(valsSlab) {
				valsSlab[slabIdx] = v
				h[canonName] = valsSlab[slabIdx : slabIdx+1 : slabIdx+1]
				slabIdx++
				return
			}
			h[canonName] = []string{v}
			return
		}
		vals := toValues(valData)
		if existing := h[canonName]; existing != nil {
			h[canonName] = append(existing, vals...)
		} else {
			h[canonName] = vals
		}
	})
	return h
}

// mergeTo decodes hs directly into dst without allocating an intermediate http.Header map.
func (hs HTTPHeaders) mergeTo(dst http.Header) {
	if len(hs) == 0 {
		return
	}
	hs.decodeEach(func(canonName string, valData []byte) {
		if bytes.IndexByte(valData, '\n') < 0 {
			dst[canonName] = append(dst[canonName], string(valData))
			return
		}
		rest := valData
		for {
			i := bytes.IndexByte(rest, '\n')
			if i < 0 {
				dst[canonName] = append(dst[canonName], string(rest))
				break
			}
			dst[canonName] = append(dst[canonName], string(rest[:i]))
			rest = rest[i+1:]
		}
	})
}

func (hs HTTPHeaders) decodeEach(fn func(canonName string, valData []byte)) {
	idxTbl := shortHeaderIndexes.Load()
	rest := []byte(hs)
	for {
		var item []byte
		sepIdx := bytes.IndexByte(rest, 0)
		if sepIdx < 0 {
			item = rest
		} else {
			item = rest[:sepIdx]
			rest = rest[sepIdx+1:]
		}

		if len(item) > 0 {
			headerType := item[0]
			data := item[1:]
			var canonName string
			var valData []byte
			if headerType < MaxShortHeader {
				canonName = idxTbl.getCanonicalName(int(headerType))
				valData = data
			} else if colon := bytes.IndexByte(data, ':'); colon >= 0 {
				canonName = textproto.CanonicalMIMEHeaderKey(string(data[:colon]))
				valData = data[colon+1:]
			}
			if canonName != "" && len(valData) > 0 {
				fn(canonName, valData)
			}
		}

		if sepIdx < 0 {
			break
		}
	}
}
