/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package file

// Code from macaroni-os/mark-devkit project

import (
	"fmt"
	"io"
	"os"

	"github.com/geaaru/tar-formers/pkg/tools"
)

type FileHashesReader struct {
	fd     *os.File
	hashes *tools.FileHashesWriter
}

// NewFileHashesReader creates a reader that calculates
// the md5, sha512 and blake2b hashes.
func NewFileHashesReader(file string) (*FileHashesReader, error) {
	return NewFileHashesReaderWithHashes(file, tools.DefaultFileHashes())
}

// NewFileHashesReaderWithHashes creates a reader that calculates
// the hashes of the algorithms in input.
func NewFileHashesReaderWithHashes(file string, algos []string) (*FileHashesReader, error) {
	hashes, err := tools.NewFileHashesWriterWithHashes(algos)
	if err != nil {
		return nil, err
	}

	fd, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("error on open file %s: %s",
			file, err.Error())
	}

	return &FileHashesReader{
		fd:     fd,
		hashes: hashes,
	}, nil
}

func (f *FileHashesReader) Read(b []byte) (int, error) {
	n, err := f.fd.Read(b)
	if n > 0 {
		// Update the hashes also when the read returns
		// data and an error.
		if _, errHash := f.hashes.Write(b[:n]); errHash != nil {
			return n, errHash
		}
	}

	return n, err
}

func (f *FileHashesReader) Close() error {
	return f.fd.Close()
}

func (f *FileHashesReader) Size() int64 {
	return f.hashes.Size()
}

func (f *FileHashesReader) MD5() string {
	return f.hashes.MD5()
}

func (f *FileHashesReader) Sha256() string {
	return f.hashes.Sha256()
}

func (f *FileHashesReader) Sha512() string {
	return f.hashes.Sha512()
}

func (f *FileHashesReader) Blake2b() string {
	return f.hashes.Blake2b()
}

// Checksums returns the hex sum of all the calculated algorithms.
func (f *FileHashesReader) Checksums() map[string]string {
	return f.hashes.Checksums()
}

func GetFileHashes(f string) (*FileHashesReader, error) {
	return GetFileHashesWithAlgos(f, tools.DefaultFileHashes())
}

// GetFileHashesWithAlgos reads the file and calculates the
// hashes of the algorithms in input.
func GetFileHashesWithAlgos(f string, algos []string) (*FileHashesReader, error) {
	reader, err := NewFileHashesReaderWithHashes(f, algos)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	buffer := make([]byte, 1024)
	for {
		_, err = reader.Read(buffer)
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
	}

	return reader, nil
}

func GetFileMd5(f string) (string, error) {
	reader, err := GetFileHashes(f)
	if err != nil {
		return "", err
	}
	return reader.MD5(), nil
}

func GetFileSha512(f string) (string, error) {
	reader, err := GetFileHashes(f)
	if err != nil {
		return "", err
	}
	return reader.Sha512(), nil
}

func GetFileBlake2b(f string) (string, error) {
	reader, err := GetFileHashes(f)
	if err != nil {
		return "", err
	}
	return reader.Blake2b(), nil
}
