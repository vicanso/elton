// MIT License

// Copyright (c) 2022 Tree Xie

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
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
)

type MultipartForm struct {
	w           *multipart.Writer
	file        *os.File
	tmpfile     string
	contentType string
}

// NewMultipartForm returns a new multipart form,
// the form data will be saved as tmp file for less memory.
func NewMultipartForm() *MultipartForm {
	return &MultipartForm{}
}

func (f *MultipartForm) newFileBuffer() error {
	if f.w != nil {
		return nil
	}
	file, err := os.CreateTemp("", "multipart-form-")
	if err != nil {
		return err
	}
	f.file = file
	f.tmpfile = file.Name()
	f.w = multipart.NewWriter(file)
	f.contentType = f.w.FormDataContentType()
	return nil
}

// AddField adds a field to form
func (f *MultipartForm) AddField(name, value string) error {
	err := f.newFileBuffer()
	if err != nil {
		return err
	}
	return f.w.WriteField(name, value)
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

func escapeQuotes(s string) string {
	return quoteEscaper.Replace(s)
}

// AddFile add a file to form, if the reader is nil, the filename will be used to open as reader
func (f *MultipartForm) AddFile(name, filename string, reader ...io.Reader) error {
	err := f.newFileBuffer()
	if err != nil {
		return err
	}
	var r io.Reader
	if len(reader) != 0 {
		r = reader[0]
	} else {
		file, err := os.Open(filename)
		if err != nil {
			return err
		}
		// 调整filename
		filename = filepath.Base(filename)
		defer func() {
			_ = file.Close()
		}()
		r = file
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition",
		fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
			escapeQuotes(name), escapeQuotes(filename)))
	ext := filepath.Ext(filename)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	fw, err := f.w.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(fw, r)
	if err != nil {
		return err
	}
	return nil
}

// Reader closes the multipart write buffer and opens the backing temp file for reading.
func (f *MultipartForm) Reader() (io.ReadCloser, error) {
	if f.w == nil {
		return nil, errors.New("multi part is nil")
	}
	err := f.w.Close()
	f.w = nil
	var closeErr error
	if f.file != nil {
		closeErr = f.file.Close()
		f.file = nil
	}
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return os.Open(f.tmpfile)
}

// Close closes the writer, backing file, and removes the tmpfile
func (f *MultipartForm) Close() error {
	var errs []error
	if f.w != nil {
		if err := f.w.Close(); err != nil {
			errs = append(errs, err)
		}
		f.w = nil
	}
	if f.file != nil {
		if err := f.file.Close(); err != nil {
			errs = append(errs, err)
		}
		f.file = nil
	}
	if f.tmpfile != "" {
		if err := os.Remove(f.tmpfile); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		f.tmpfile = ""
	}
	return errors.Join(errs...)
}

// ContentType returns the content type of form
func (f *MultipartForm) ContentType() string {
	return f.contentType
}
