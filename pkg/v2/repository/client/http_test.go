/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package client

import (
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

const httpTestContent = "package content"

func newHttpTestClient(t *testing.T, urls []string, auth map[string]string) *HttpClient {
	t.Helper()

	cfg := config.NewAniseConfig(nil)
	cfg.System.PkgsCachePath = filepath.Join(t.TempDir(), "packages")
	cfg.System.TmpDirBase = t.TempDir()

	repo := config.NewAniseRepository("test", "http", "", urls, 0, true, true)
	if auth != nil {
		repo.Authentication = auth
	}

	return &HttpClient{Config: cfg, Repository: repo}
}

// newHttpTestServer serves the package under /repo and records the
// Authorization header received.
func newHttpTestServer(t *testing.T, authHeader *string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authHeader != nil {
			*authHeader = r.Header.Get("Authorization")
		}
		switch r.URL.Path {
		case "/repo/a-test-1.0.package.tar.zst", "/repo/repository.yaml":
			fmt.Fprint(w, httpTestContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHttpClientDownloadArtifact(t *testing.T) {
	sha256sum := fmt.Sprintf("%x", sha256.Sum256([]byte(httpTestContent)))
	sha512sum := fmt.Sprintf("%x", sha512.Sum512([]byte(httpTestContent)))

	for _, test := range []struct {
		name      string
		checksums artifact.Checksums
		badFirst  bool
		fail      bool
	}{
		{
			name:      "legacy repository with only sha256",
			checksums: artifact.Checksums{"sha256": sha256sum},
		},
		{
			name: "repository with multiple checksums",
			checksums: artifact.Checksums{
				"sha256": sha256sum, "sha512": sha512sum,
			},
		},
		{
			name:      "failover to the second url",
			checksums: artifact.Checksums{"sha256": sha256sum},
			badFirst:  true,
		},
		{
			name:      "checksum mismatch",
			checksums: artifact.Checksums{"sha256": "wrong"},
			fail:      true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			auth := ""
			srv := newHttpTestServer(t, &auth)

			urls := []string{srv.URL + "/repo"}
			if test.badFirst {
				urls = []string{srv.URL + "/missing", srv.URL + "/repo"}
			}
			c := newHttpTestClient(t, urls, map[string]string{"token": "secret"})

			a := artifact.NewPackageArtifact("a-test-1.0.package.tar.zst")
			a.Checksums = test.checksums

			err := c.DownloadArtifact(a, "test")
			cacheFile := filepath.Join(
				c.Config.GetSystem().GetSystemPkgsCacheDirPath(),
				"a-test-1.0.package.tar.zst")

			if _, errPart := os.Stat(cacheFile + ".part"); !os.IsNotExist(errPart) {
				t.Errorf("unexpected part file")
			}

			if test.fail {
				if err == nil {
					t.Fatal("expected error")
				}
				if _, errStat := os.Stat(cacheFile); !os.IsNotExist(errStat) {
					t.Errorf("unexpected file in cache")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			if a.CachePath != cacheFile {
				t.Errorf("expected cache path %s, got %s", cacheFile, a.CachePath)
			}
			data, err := os.ReadFile(cacheFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != httpTestContent {
				t.Errorf("unexpected content %q", string(data))
			}
			if auth != "token secret" {
				t.Errorf("unexpected authorization header %q", auth)
			}

			// Remove the file to check that Verify uses the
			// checksums calculated on download.
			os.Remove(cacheFile)
			if err := a.Verify(); err != nil {
				t.Errorf("unexpected verify error: %s", err.Error())
			}
		})
	}
}

func TestHttpClientDownloadArtifactTruncatedBody(t *testing.T) {
	const payload = "package content"
	for _, tc := range []struct {
		name      string
		responses []int // -1 is a test marker for a truncated HTTP 200.
		wantFail  bool
	}{
		{"next mirror", []int{-1, 200}, false},
		{"shares the header retry budget", []int{503, -1, 200}, false},
		{"exhausts the retry budget", []int{-1, -1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := make([]atomic.Int32, len(tc.responses))
			urls := make([]string, 0, len(tc.responses))
			for idx, response := range tc.responses {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits[idx].Add(1)
					if r.Header.Get("Authorization") != "token test-token" {
						t.Error("authorization not preserved across mirrors")
					}
					switch response {
					case -1:
						w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
						w.WriteHeader(http.StatusOK)
						fmt.Fprint(w, payload[:4])
					case 200:
						fmt.Fprint(w, payload)
					default:
						w.WriteHeader(response)
					}
				}))
				t.Cleanup(srv.Close)
				urls = append(urls, srv.URL)
			}
			client := newHttpTestClient(t, urls, map[string]string{"token": "test-token"})
			client.Config.General.ClientRetries = len(urls) - 1
			a := artifact.NewPackageArtifact("package.tar.zst")
			a.Checksums = artifact.Checksums{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
			err := client.DownloadArtifact(a, "test")
			for idx := range hits {
				if n := hits[idx].Load(); n != 1 {
					t.Errorf("mirror %d: got %d requests, want one", idx, n)
				}
			}
			cache := filepath.Join(client.Config.GetSystem().GetSystemPkgsCacheDirPath(), "package.tar.zst")
			if _, err := os.Stat(cache + ".part"); !os.IsNotExist(err) {
				t.Errorf("staging file was not cleaned: %v", err)
			}
			if tc.wantFail {
				if err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
					t.Errorf("expected a truncated download error, got %v", err)
				}
				if _, err := os.Stat(cache); !os.IsNotExist(err) {
					t.Errorf("unexpected cache file: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(cache)
			if err != nil || string(data) != payload {
				t.Fatalf("unexpected cache data %q, err=%v", data, err)
			}
			if err := a.Verify(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHttpClientDownloadFile(t *testing.T) {
	srv := newHttpTestServer(t, nil)

	c := newHttpTestClient(t, []string{srv.URL + "/repo"}, nil)
	file, err := c.DownloadFile("repository.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file)

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != httpTestContent {
		t.Errorf("unexpected content %q", string(data))
	}

	_, err = c.DownloadFile("missing.yaml")
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestHttpClientRetries(t *testing.T) {
	for _, test := range []struct {
		name     string
		retries  int
		urls     int
		failures int
		expected int
		fail     bool
	}{
		{name: "no retries", retries: 0, urls: 1, failures: 1, expected: 0, fail: true},
		{name: "retries on the same url", retries: 2, urls: 1, failures: 2, expected: 2},
		{name: "retries exhausted", retries: 2, urls: 1, failures: 3, expected: 2, fail: true},
		{name: "every url is tried", retries: 0, urls: 3, failures: 2, expected: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			var mutex sync.Mutex
			reqs := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mutex.Lock()
				reqs++
				n := reqs
				mutex.Unlock()
				if n <= test.failures {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprint(w, httpTestContent)
			}))
			t.Cleanup(srv.Close)

			urls := []string{}
			for i := 0; i < test.urls; i++ {
				urls = append(urls, srv.URL+"/repo")
			}
			c := newHttpTestClient(t, urls, nil)
			c.Config.GetGeneral().ClientRetries = test.retries

			_, service, err := c.newRestGuard()
			if err != nil {
				t.Fatal(err)
			}
			if service.Retries != test.expected {
				t.Errorf("expected %d retries, got %d", test.expected, service.Retries)
			}

			file, err := c.DownloadFile("repository.yaml")
			if test.fail {
				if err == nil {
					os.Remove(file)
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			os.Remove(file)
		})
	}
}

func TestHttpClientRestGuardShared(t *testing.T) {
	c := newHttpTestClient(t, []string{"http://localhost/repo"}, nil)
	c.Config.GetGeneral().ClientMultiFetch = 8

	rg, service, err := c.newRestGuard()
	if err != nil {
		t.Fatal(err)
	}
	rg2, service2, err := c.newRestGuard()
	if err != nil {
		t.Fatal(err)
	}
	if rg != rg2 || service != service2 {
		t.Error("expected the same rest-guard and service")
	}
	if c.MaxParallelDownloads() != 8 {
		t.Errorf("expected 8 parallel downloads, got %d", c.MaxParallelDownloads())
	}
	if service.HasRateLimiter() {
		t.Error("unexpected rate limiter")
	}

	c.Config.GetGeneral().ClientMultiFetch = 0
	if c.MaxParallelDownloads() != 1 {
		t.Errorf("expected 1 parallel download, got %d", c.MaxParallelDownloads())
	}
}

func TestHttpClientRateLimiter(t *testing.T) {
	for _, test := range []struct {
		name     string
		limit    int
		duration string
		expected float64 // requests every second after the burst
	}{
		{name: "default duration", limit: 5, expected: 1},
		{name: "custom duration", limit: 5, duration: "500ms", expected: 2},
		{name: "invalid duration", limit: 3, duration: "fast", expected: 1},
		{name: "zero duration", limit: 3, duration: "0s", expected: 1},
		{name: "disabled", limit: 0, duration: "2s"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := newHttpTestClient(t, []string{"http://localhost/repo"}, nil)
			c.Config.GetGeneral().ClientRateLimit = test.limit
			c.Config.GetGeneral().ClientRateDuration = test.duration

			_, service, err := c.newRestGuard()
			if err != nil {
				t.Fatal(err)
			}

			if test.limit == 0 {
				if service.HasRateLimiter() {
					t.Error("unexpected rate limiter")
				}
				return
			}

			if !service.HasRateLimiter() {
				t.Fatal("expected rate limiter")
			}
			if service.GetRateLimiter().Burst() != test.limit {
				t.Errorf("expected burst %d, got %d", test.limit,
					service.GetRateLimiter().Burst())
			}
			if float64(service.GetRateLimiter().Limit()) != test.expected {
				t.Errorf("expected limit %v, got %v", test.expected,
					service.GetRateLimiter().Limit())
			}
		})
	}
}
