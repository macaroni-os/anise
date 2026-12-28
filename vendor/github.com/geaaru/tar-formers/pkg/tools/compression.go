/*
Copyright © 2021-2026 Daniele Rondina <geaaru@macaronios.org>

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU General Public License for more details.

You should have received a copy of the GNU General Public License
along with this program. If not, see <http://www.gnu.org/licenses/>.
*/
package tools

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	bzip2 "github.com/dsnet/compress/bzip2"
	zstd "github.com/klauspost/compress/zstd"
	gzip "github.com/klauspost/pgzip"
	xz "github.com/ulikunitz/xz"
)

type CompressionMode string

const (
	None  CompressionMode = "none"
	Gzip  CompressionMode = "gz"
	Zstd  CompressionMode = "zstd"
	Xz    CompressionMode = "xz"
	Bzip2 CompressionMode = "bz2"
)

type TarCompressionOpts struct {
	UseExt         bool
	Mode           CompressionMode
	FileWriter     io.WriteCloser
	CompressWriter io.WriteCloser
}

type TarReaderCompressionOpts struct {
	UseExt         bool
	Mode           CompressionMode
	CompressReader io.ReadCloser
	FileReader     io.ReadCloser
}

func (c *CompressionMode) Ext() (ans string) {
	switch *c {
	case Gzip:
		ans = ".gz"
	case Zstd:
		ans = ".zst"
	case Xz:
		ans = ".xz"
	case Bzip2:
		ans = ".bz2"
	}
	return
}

func ParseCompressionMode(s string) CompressionMode {
	ans := None

	if s == "gz" || s == "gzip" {
		ans = Gzip
	} else if s == "zstd" || s == "zst" {
		ans = Zstd
	} else if s == "xz" {
		ans = Xz
	} else if s == "bz2" || s == "bzip2" {
		ans = Bzip2
	}

	return ans
}

func GetCompressionMode(file string) CompressionMode {
	cMode := None

	if strings.HasSuffix(file, ".gz") || strings.HasSuffix(file, ".gzip") {
		cMode = Gzip
	} else if strings.HasSuffix(file, ".zstd") || strings.HasSuffix(file, ".zst") {
		cMode = Zstd
	} else if strings.HasSuffix(file, ".xz") {
		cMode = Xz
	} else if strings.HasSuffix(file, ".bz2") || strings.HasSuffix(file, ".bzip2") {
		cMode = Bzip2
	}
	return cMode
}

func NewTarCompressionOpts(useExt bool) *TarCompressionOpts {
	return &TarCompressionOpts{
		UseExt:         useExt,
		FileWriter:     nil,
		CompressWriter: nil,
	}
}

func NewTarReaderCompressionOpts(useExt bool) *TarReaderCompressionOpts {
	return &TarReaderCompressionOpts{
		UseExt:         useExt,
		FileReader:     nil,
		CompressReader: nil,
	}
}

func (o *TarReaderCompressionOpts) Close() {
	if o.CompressReader != nil {
		o.CompressReader.Close()
		o.CompressReader = nil
	}

	if o.FileReader != nil {
		o.FileReader.Close()
		o.FileReader = nil
	}
}

func (o *TarCompressionOpts) Close() {
	if o.CompressWriter != nil {
		o.CompressWriter.Close()
		o.CompressWriter = nil
	}

	if o.FileWriter != nil {
		o.FileWriter.Close()
		o.FileWriter = nil
	}
}

type NopCloseWriter struct {
	*bufio.Writer
}

type NopCloseReader struct {
	io.Reader
}

func NewNopCloseWriter(buf *bufio.Writer) *NopCloseWriter {
	return &NopCloseWriter{Writer: buf}
}

func (ncw *NopCloseWriter) Close() error {
	return ncw.Flush()
}

func NewNopCloseReader(r io.Reader) *NopCloseReader {
	return &NopCloseReader{Reader: r}
}

func (ncw *NopCloseReader) Close() error {
	return nil
}

// PrepareTarReader opens the input and initializes its decompressor. If setup
// fails, it closes the input and leaves opts available for another attempt.
func PrepareTarReader(file string, opts *TarReaderCompressionOpts) (err error) {
	if opts.FileReader != nil || opts.CompressReader != nil {
		return fmt.Errorf("tar reader is already prepared; close it before reuse")
	}
	var fileReader, compressReader io.ReadCloser
	cMode := None
	if file == "-" {
		// POST: Using stdin for read
		fileReader = NewNopCloseReader(bufio.NewReader(os.Stdin))
		if !opts.UseExt {
			cMode = opts.Mode
		}
	} else {
		f, err := os.OpenFile(file, os.O_RDONLY, 0666)
		if err != nil {
			return fmt.Errorf("Error on open file %s: %s", file, err.Error())
		}
		fileReader = f
		if opts.UseExt {
			cMode = GetCompressionMode(file)
		} else {
			cMode = opts.Mode
		}
	}
	defer func() {
		if err != nil {
			fileReader.Close()
		}
	}()

	switch cMode {
	case Gzip:
		compressReader, err = gzip.NewReader(fileReader)
	case Zstd:
		var r *zstd.Decoder
		r, err = zstd.NewReader(fileReader)
		if err == nil {
			compressReader = r.IOReadCloser()
		}
	case Xz:
		var r *xz.Reader
		r, err = xz.NewReader(fileReader)
		if err == nil {
			compressReader = NewNopCloseReader(r)
		}
	case Bzip2:
		compressReader, err = bzip2.NewReader(fileReader, nil)
	}
	if err != nil {
		return err
	}
	opts.FileReader = fileReader
	opts.CompressReader = compressReader
	return nil
}

// PrepareTarWriter creates the output and initializes its compressor. Failed
// setup closes an opened file and does not publish partial writer state.
func PrepareTarWriter(file string, opts *TarCompressionOpts) (err error) {
	if opts.FileWriter != nil || opts.CompressWriter != nil {
		return fmt.Errorf("tar writer is already prepared; close it before reuse")
	}
	var fileWriter, compressWriter io.WriteCloser
	cMode := None
	if file == "-" {
		// POST: Using stdout for write
		fileWriter = NewNopCloseWriter(bufio.NewWriter(os.Stdout))
		if !opts.UseExt {
			cMode = opts.Mode
		}
	} else {
		f, err := os.Create(file)
		if err != nil {
			return fmt.Errorf("Error on create file %s: %s", file, err.Error())
		}
		fileWriter = f
		if opts.UseExt {
			cMode = GetCompressionMode(file)
		} else {
			cMode = opts.Mode
		}
	}
	defer func() {
		// Do not flush stdout's buffered partial stream after failed setup.
		if err != nil && file != "-" {
			fileWriter.Close()
		}
	}()

	switch cMode {
	case Gzip:
		w := gzip.NewWriter(fileWriter)
		w.SetConcurrency(1<<20, runtime.NumCPU())
		compressWriter = w
	case Zstd:
		compressWriter, err = zstd.NewWriter(fileWriter)
	case Xz:
		compressWriter, err = xz.NewWriter(fileWriter)
	case Bzip2:
		compressWriter, err = bzip2.NewWriter(fileWriter, nil)
	}
	if err != nil {
		return err
	}
	opts.FileWriter = fileWriter
	opts.CompressWriter = compressWriter
	return nil
}
