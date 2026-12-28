/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	repositoriesDir = "repositories"
	metaDir         = ".meta"
	tmpDir          = "tmp"
)

// Entry describes a file of the cache.
type Entry struct {
	Repository string `json:"repository"`
	// Url received from the client.
	Source string `json:"source"`
	// Url used to retrieve the file.
	Upstream  string            `json:"upstream"`
	File      string            `json:"file"`
	Size      int64             `json:"size"`
	Checksums map[string]string `json:"checksums"`
	Fetched   time.Time         `json:"fetched"`
}

// Match checks all the expected checksums. The entries always have all
// the algorithms accepted by the protocol.
func (e *Entry) Match(expected map[string]string) bool {
	for algo, sum := range expected {
		if e.Checksums[algo] != sum {
			return false
		}
	}
	return true
}

// Cache stores the files. Every repository has its directory, with a
// directory for every url: the name of the repository is defined by the
// clients and the same name could be used for different repositories.
//
//	repositories/<name>/<sha256 of the url>/<file>
//	repositories/<name>/<sha256 of the url>/.meta/<file>.json
//	tmp/
type Cache struct {
	dir string
	// Protects the file and its metadata, that are replaced together.
	mutex sync.RWMutex
}

func NewCache(dir string) (*Cache, error) {
	c := &Cache{dir: dir}
	// Remove the partial files of a previous execution.
	err := os.RemoveAll(filepath.Join(dir, tmpDir))
	if err != nil {
		return nil, err
	}
	for _, d := range []string{repositoriesDir, tmpDir} {
		err = os.MkdirAll(filepath.Join(dir, d), 0700)
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

// nameDir returns the directory of the name of a repository. Different names
// always have different directories and the name can't leave the cache.
func (c *Cache) nameDir(name string) string {
	dir := url.PathEscape(name)
	if dir == "" {
		dir = "%"
	} else if dir[0] == '.' {
		dir = "%2E" + dir[1:]
	}
	return filepath.Join(c.dir, repositoriesDir, dir)
}

// repositoryDir returns the directory of an url of the repository.
func (c *Cache) repositoryDir(name, upstream string) string {
	sum := sha256.Sum256([]byte(upstream))
	return filepath.Join(c.nameDir(name), hex.EncodeToString(sum[:8]))
}

func metaPath(dir, file string) string {
	return filepath.Join(dir, metaDir, file+".json")
}

func (c *Cache) tempFile() (string, error) {
	fd, err := os.CreateTemp(filepath.Join(c.dir, tmpDir), "download")
	if err != nil {
		return "", err
	}
	return fd.Name(), fd.Close()
}

func readEntry(file string) (*Entry, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	e := &Entry{}
	return e, json.Unmarshal(data, e)
}

// get returns the entry or nil if it isn't available. An entry with a
// missing or truncated file is ignored.
func (c *Cache) get(name, upstream, file string) (*Entry, string) {
	dir := c.repositoryDir(name, upstream)
	e, err := readEntry(metaPath(dir, file))
	if err != nil || e.Upstream != upstream || e.Repository != name {
		return nil, ""
	}
	p := filepath.Join(dir, file)
	info, err := os.Stat(p)
	if err != nil || info.Size() != e.Size {
		return nil, ""
	}
	return e, p
}

// Get returns the entry or nil if it isn't available.
func (c *Cache) Get(name, upstream, file string) *Entry {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	e, _ := c.get(name, upstream, file)
	return e
}

// Open returns the entry with its content or nil if it isn't available.
func (c *Cache) Open(name, upstream, file string) (*Entry, *os.File) {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	e, p := c.get(name, upstream, file)
	if e == nil {
		return nil, nil
	}
	fd, err := os.Open(p)
	if err != nil {
		return nil, nil
	}
	return e, fd
}

// Store moves the downloaded file in the cache.
func (c *Cache) Store(e *Entry, tmpFile string) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tmpMeta, err := c.tempFile()
	if err != nil {
		return err
	}
	defer os.Remove(tmpMeta)
	err = os.WriteFile(tmpMeta, data, 0600)
	if err != nil {
		return err
	}

	c.mutex.Lock()
	defer c.mutex.Unlock()

	dir := c.repositoryDir(e.Repository, e.Upstream)
	meta := metaPath(dir, e.File)
	err = os.MkdirAll(filepath.Dir(meta), 0700)
	if err != nil {
		return err
	}
	// Without metadata the file isn't used: an interruption doesn't leave
	// the new file with the old checksums.
	err = os.Remove(meta)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	err = os.Rename(tmpFile, filepath.Join(dir, e.File))
	if err != nil {
		return err
	}
	return os.Rename(tmpMeta, meta)
}

func (c *Cache) isExpired(cfg *Config, dir, file string) bool {
	e, err := readEntry(metaPath(dir, file))
	if err != nil {
		return true
	}
	u, err := url.Parse(e.Source)
	if err != nil {
		return true
	}
	// The repository could be removed or changed in the configuration.
	up := cfg.Resolve(e.Repository, u)
	return up == nil || up.Url.String() != e.Upstream ||
		up.Repo.Expired(e.File, e.Fetched)
}

// Gc removes the expired files and the files of the repositories no
// more configured.
func (c *Cache) Gc(cfg *Config) (int, error) {
	return c.clean(filepath.Join(c.dir, repositoriesDir), func(dir, file string) bool {
		return c.isExpired(cfg, dir, file)
	})
}

// Clean removes the files of the repository selected by the function. All
// the urls of the repository are cleaned.
func (c *Cache) Clean(name string, remove func(file string) bool) (int, error) {
	return c.clean(c.nameDir(name), func(dir, file string) bool {
		return remove(file)
	})
}

// CleanAll removes the files of all the repositories selected by the function.
func (c *Cache) CleanAll(remove func(file string) bool) (int, error) {
	return c.clean(filepath.Join(c.dir, repositoriesDir), func(dir, file string) bool {
		return remove(file)
	})
}

func (c *Cache) clean(base string, remove func(dir, file string) bool) (int, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	removed := 0
	dirs := []string{}
	if _, err := os.Stat(base); os.IsNotExist(err) {
		return 0, nil
	}
	err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != filepath.Join(c.dir, repositoriesDir) {
				dirs = append(dirs, p)
			}
			return nil
		}

		dir, file := filepath.Split(p)
		if filepath.Base(dir) == metaDir {
			// Metadata without file.
			data := filepath.Join(filepath.Dir(filepath.Clean(dir)),
				strings.TrimSuffix(file, ".json"))
			if _, err := os.Stat(data); os.IsNotExist(err) {
				return os.Remove(p)
			}
			return nil
		}
		if !remove(dir, file) {
			return nil
		}
		removed++
		err = os.Remove(metaPath(dir, file))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		return os.Remove(p)
	})
	if err != nil {
		return removed, err
	}

	// The remove fails if the directory isn't empty.
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i])
	}
	return removed, nil
}
