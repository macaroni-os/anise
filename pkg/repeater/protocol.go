/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repeater

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

const (
	// FilesPath is the path used to retrieve a file (GET).
	FilesPath = "/v1/files/"
	// PrefetchPath is the path used to store a file in the cache of
	// the repeater without receiving it (POST).
	PrefetchPath = "/v1/prefetch/"
	HealthPath   = "/v1/health"
	// RepositoriesPath is the path used to clean the cache of a repository:
	// POST <name>/flush (repository.yaml and trees), DELETE <name> (all the
	// files). Without the name the operation is for all the repositories.
	RepositoriesPath = "/v1/repositories/"

	// HeaderRepository contains the name of the repository.
	HeaderRepository = "X-Anise-Repository"
	// HeaderUpstream contains an url of the repository. It could be
	// present multiple times.
	HeaderUpstream = "X-Anise-Upstream"
	// HeaderChecksum contains the expected checksums of the file with
	// the format <algo>=<hex>,<algo>=<hex>.
	HeaderChecksum = "X-Anise-Checksum"
	// HeaderCache contains the status of the file: HIT, MISS, STALE or
	// ABSENT.
	HeaderCache = "X-Anise-Cache"

	CacheHit   = "HIT"
	CacheMiss  = "MISS"
	CacheStale = "STALE"
	// CacheAbsent is the status of a file not loaded in a passive repeater
	// (code 404): it must be retrieved from the urls of the repository.
	CacheAbsent = "ABSENT"

	// DefaultPort is the port used when it isn't defined.
	DefaultPort = "8443"
)

// CleanResult is the answer of the operations that clean the cache.
type CleanResult struct {
	// Name of the repository, empty for all the repositories.
	Repository string `json:"repository,omitempty"`
	// Number of files removed.
	Removed int `json:"removed"`
}

var fileRegex = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+~:@=-]*$`)

// ValidFile checks that name is a simple file name. The files of a
// repository are always in the base directory.
func ValidFile(name string) bool {
	return len(name) <= 255 && fileRegex.MatchString(name)
}

// IsPackageFile returns true for the packages and their extra metadata, false
// for the files that describe the version of the repository
// (repository.yaml, tree.tar.zst, compilertree.tar.zst, etc.). The names of the
// trees are configurable: only the files of the packages are checked.
func IsPackageFile(name string) bool {
	return strings.Contains(name, ".package.tar") ||
		strings.Contains(name, ".extra-metadata.json")
}

// FormatChecksums returns the value of the header HeaderChecksum.
func FormatChecksums(sums map[string]string) string {
	ans := []string{}
	for algo, sum := range sums {
		switch algo {
		case "sha256", "sha512", "blake2b":
			ans = append(ans, algo+"="+sum)
		}
	}
	sort.Strings(ans)
	return strings.Join(ans, ",")
}

// ParseChecksums parses the value of the header HeaderChecksum.
func ParseChecksums(v string) (map[string]string, error) {
	ans := make(map[string]string, 0)
	if v == "" {
		return ans, nil
	}
	for _, s := range strings.Split(v, ",") {
		algo, sum, _ := strings.Cut(strings.TrimSpace(s), "=")
		size := 64
		switch algo {
		case "sha256":
			size = 32
		case "sha512", "blake2b":
		default:
			return nil, fmt.Errorf("unsupported checksum %q", algo)
		}
		if data, err := hex.DecodeString(sum); err != nil || len(data) != size {
			return nil, fmt.Errorf("invalid %s checksum", algo)
		}
		ans[algo] = strings.ToLower(sum)
	}
	return ans, nil
}

func normalizeHost(u *url.URL) string {
	host := strings.ToLower(u.Host)
	switch u.Scheme {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	}
	return host
}

// NormalizeUpstream parses the url of a repository. The urls with a
// path that could be interpreted in different ways are refused.
func NormalizeUpstream(uri string) (*url.URL, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil, errors.New("invalid url")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return nil, errors.New("the url contains unsupported elements")
	}
	p := strings.TrimRight(u.Path, "/")
	if p != "" && path.Clean(p) != p {
		return nil, errors.New("invalid path in the url")
	}
	return &url.URL{Scheme: u.Scheme, Host: normalizeHost(u), Path: p}, nil
}

// MatchUrl checks if the url u is under the url of the pattern. The
// host of the pattern could contain wildcards (https://*.mydomain.org/repo).
func MatchUrl(pattern string, u *url.URL) bool {
	_, ok := CutUrl(pattern, u)
	return ok
}

// CutUrl returns the path of the url u under the url of the pattern and
// if the pattern matches.
func CutUrl(pattern string, u *url.URL) (string, bool) {
	p, err := url.Parse(pattern)
	if err != nil || p.Scheme != u.Scheme || p.Host == "" {
		return "", false
	}

	phost, host := normalizeHost(p), normalizeHost(u)
	if phost != host {
		// The port must be always the same.
		pu, uu := url.URL{Host: phost}, url.URL{Host: host}
		if pu.Port() != uu.Port() {
			return "", false
		}
		if ok, err := path.Match(pu.Hostname(), uu.Hostname()); err != nil || !ok {
			return "", false
		}
	}

	base := strings.TrimRight(p.Path, "/")
	rest, ok := strings.CutPrefix(u.Path, base)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return "", false
	}
	return rest, true
}

// MatchUrls checks if the url u matches with one of the patterns.
func MatchUrls(patterns []string, u *url.URL) bool {
	for _, p := range patterns {
		if MatchUrl(p, u) {
			return true
		}
	}
	return false
}
