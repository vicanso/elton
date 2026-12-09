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

package elton

import (
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

const weakTagPrefix = "W/"

var (
	canonHeaderIfModifiedSince = textproto.CanonicalMIMEHeaderKey(HeaderIfModifiedSince)
	canonHeaderIfNoneMatch     = textproto.CanonicalMIMEHeaderKey(HeaderIfNoneMatch)
	canonHeaderCacheControl    = textproto.CanonicalMIMEHeaderKey(HeaderCacheControl)
	canonHeaderLastModified    = textproto.CanonicalMIMEHeaderKey(HeaderLastModified)
	canonHeaderETag            = textproto.CanonicalMIMEHeaderKey(HeaderETag)
)

func headerFirst(h http.Header, canonKey string) string {
	if h == nil {
		return ""
	}
	if v := h[canonKey]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func parseTwoDigits(s string) (int, bool) {
	d0, d1 := s[0], s[1]
	if d0 < '0' || d0 > '9' || d1 < '0' || d1 > '9' {
		return 0, false
	}
	return int(d0-'0')*10 + int(d1-'0'), true
}

func parseFourDigits(s string) (int, bool) {
	hi, ok1 := parseTwoDigits(s[:2])
	lo, ok2 := parseTwoDigits(s[2:4])
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

func parseMonthShort(s string) (time.Month, bool) {
	switch s {
	case "Jan":
		return time.January, true
	case "Feb":
		return time.February, true
	case "Mar":
		return time.March, true
	case "Apr":
		return time.April, true
	case "May":
		return time.May, true
	case "Jun":
		return time.June, true
	case "Jul":
		return time.July, true
	case "Aug":
		return time.August, true
	case "Sep":
		return time.September, true
	case "Oct":
		return time.October, true
	case "Nov":
		return time.November, true
	case "Dec":
		return time.December, true
	default:
		return 0, false
	}
}

// parseRFC1123Unix parses "Mon, 02 Jan 2006 15:04:05 GMT" without allocating.
func parseRFC1123Unix(date string) (int64, bool) {
	if len(date) != len(time.RFC1123) {
		return 0, false
	}
	if date[3] != ',' || date[4] != ' ' || date[7] != ' ' || date[11] != ' ' ||
		date[16] != ' ' || date[19] != ':' || date[22] != ':' || date[25] != ' ' ||
		date[26:] != "GMT" {
		return 0, false
	}
	day, ok := parseTwoDigits(date[5:7])
	if !ok || day < 1 || day > 31 {
		return 0, false
	}
	month, ok := parseMonthShort(date[8:11])
	if !ok {
		return 0, false
	}
	year, ok := parseFourDigits(date[12:16])
	if !ok {
		return 0, false
	}
	hour, ok := parseTwoDigits(date[17:19])
	if !ok || hour > 23 {
		return 0, false
	}
	min, ok := parseTwoDigits(date[20:22])
	if !ok || min > 59 {
		return 0, false
	}
	sec, ok := parseTwoDigits(date[23:25])
	if !ok || sec > 59 {
		return 0, false
	}
	t := time.Date(year, month, day, hour, min, sec, 0, time.UTC)
	if t.Day() != day {
		return 0, false
	}
	return t.Unix(), true
}

func parseHTTPDate(date string) int64 {
	if unix, ok := parseRFC1123Unix(date); ok {
		return unix
	}
	t, err := http.ParseTime(date)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// hasNoCacheDirective reports whether Cache-Control contains the "no-cache" token
// without allocating slices or running regexp.
func hasNoCacheDirective(cacheControl string) bool {
	rest := cacheControl
	for rest != "" {
		var part string
		if i := strings.IndexByte(rest, ','); i >= 0 {
			part, rest = rest[:i], rest[i+1:]
		} else {
			part, rest = rest, ""
		}
		if strings.EqualFold(strings.TrimSpace(part), "no-cache") {
			return true
		}
	}
	return false
}

// etagWeakMatch 弱ETag比较：W/"xxx" 与 "xxx" 任意一侧带W/前缀均视为匹配
// （弱比较语义，见RFC 7232 2.3.2）
func etagWeakMatch(match, etag string) bool {
	if match == etag {
		return true
	}
	if s, ok := strings.CutPrefix(match, weakTagPrefix); ok && s == etag {
		return true
	}
	if s, ok := strings.CutPrefix(etag, weakTagPrefix); ok && s == match {
		return true
	}
	return false
}

// isFresh returns true if the data is fresh
func isFresh(modifiedSince, noneMatch, cacheControl, lastModified, etag string) bool {
	if modifiedSince == "" && noneMatch == "" {
		return false
	}
	// 请求端指定no-cache时不使用缓存
	if cacheControl != "" && hasNoCacheDirective(cacheControl) {
		return false
	}
	// if none match
	// "*" 表示匹配任意etag，跳过比较
	if noneMatch != "" && noneMatch != "*" {
		if etag == "" {
			return false
		}
		// If-None-Match可为逗号分隔的多个etag，任意一个弱匹配即为fresh。
		// 手写分割避免 Split/SplitSeq 的中间切片分配。
		etagStale := true
		rest := noneMatch
		for rest != "" {
			var part string
			if i := strings.IndexByte(rest, ','); i >= 0 {
				part, rest = rest[:i], rest[i+1:]
			} else {
				part, rest = rest, ""
			}
			if etagWeakMatch(strings.TrimSpace(part), etag) {
				etagStale = false
				break
			}
		}
		if etagStale {
			return false
		}
	}
	// if modified since
	if modifiedSince != "" {
		if lastModified == "" {
			return false
		}
		lastModifiedUnix := parseHTTPDate(lastModified)
		modifiedSinceUnix := parseHTTPDate(modifiedSince)
		if lastModifiedUnix == 0 || modifiedSinceUnix == 0 {
			return false
		}
		if modifiedSinceUnix < lastModifiedUnix {
			return false
		}
	}
	return true
}

// Fresh returns fresh status by judging request header and response header
func Fresh(reqHeader http.Header, resHeader http.Header) bool {
	modifiedSince := headerFirst(reqHeader, canonHeaderIfModifiedSince)
	noneMatch := headerFirst(reqHeader, canonHeaderIfNoneMatch)
	if modifiedSince == "" && noneMatch == "" {
		return false
	}
	return isFresh(
		modifiedSince,
		noneMatch,
		headerFirst(reqHeader, canonHeaderCacheControl),
		headerFirst(resHeader, canonHeaderLastModified),
		headerFirst(resHeader, canonHeaderETag),
	)
}
