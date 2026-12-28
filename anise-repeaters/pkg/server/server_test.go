/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package server

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macaroni-os/anise/pkg/repeater"
)

const testFile = "a-test-1.0.package.tar.zst"

// newTestServer creates the repeater without tls.
func newTestServer(t *testing.T, c *Config) (*Server, string) {
	t.Helper()
	c.CacheDir = t.TempDir()
	c.Tls.Disable = true
	if err := c.Init(); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func newOrigin(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

func request(t *testing.T, base, name string, prefetch bool, upstreams ...string) *http.Response {
	t.Helper()
	method, path := "GET", repeater.FilesPath
	if prefetch {
		method, path = "POST", repeater.PrefetchPath
	}
	req, err := http.NewRequest(method, base+path+testFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(repeater.HeaderRepository, name)
	for _, u := range upstreams {
		req.Header.Add(repeater.HeaderUpstream, u)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func waitFor(t *testing.T, msg string, f func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}

// slowOrigin sends the first part and waits before sending the second.
func slowOrigin(t *testing.T, requests *atomic.Int64) (string, func()) {
	unlock := make(chan struct{})
	once := sync.Once{}
	release := func() { once.Do(func() { close(unlock) }) }
	uri := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Length", "10")
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		<-unlock
		io.WriteString(w, "secon")
	})
	t.Cleanup(release)
	return uri, release
}

func TestStream(t *testing.T) {
	testStream(t, func(origin string) *Config {
		return &Config{Repositories: []*Repository{{Upstreams: []string{origin}}}}
	})
}

func TestStreamClientUpstream(t *testing.T) {
	testStream(t, func(string) *Config { return &Config{UseClientUpstream: true} })
}

func testStream(t *testing.T, cfg func(origin string) *Config) {
	requests := atomic.Int64{}
	origin, release := slowOrigin(t, &requests)
	s, uri := newTestServer(t, cfg(origin))

	// Both the clients receive the first part when the download is in progress.
	readers := []*bufio.Reader{}
	for i := 0; i < 2; i++ {
		resp := request(t, uri, "main", false, origin)
		if resp.ContentLength != 10 || resp.Header.Get(repeater.HeaderCache) != repeater.CacheMiss {
			t.Errorf("unexpected response %v", resp)
		}
		r := bufio.NewReader(resp.Body)
		buf := make([]byte, 5)
		if _, err := io.ReadFull(r, buf); err != nil || string(buf) != "first" {
			t.Fatalf("unexpected first part %q: %v", buf, err)
		}
		readers = append(readers, r)
	}
	if s.Cache.Get("main", origin, testFile) != nil {
		t.Error("partial file available in the cache")
	}

	release()
	for _, r := range readers {
		if data, err := io.ReadAll(r); err != nil || string(data) != "secon" {
			t.Errorf("unexpected second part %q: %v", data, err)
		}
	}

	waitFor(t, "file not stored", func() bool { return s.Cache.Get("main", origin, testFile) != nil })
	resp := request(t, uri, "main", false, origin)
	if v := body(t, resp); v != "firstsecon" || resp.Header.Get(repeater.HeaderCache) != repeater.CacheHit {
		t.Errorf("unexpected response from the cache %q", v)
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("%d requests to the origin", n)
	}
}

func TestStreamClientClosed(t *testing.T) {
	requests := atomic.Int64{}
	origin, release := slowOrigin(t, &requests)
	s, uri := newTestServer(t, &Config{Repositories: []*Repository{{Upstreams: []string{origin}}}})
	request(t, uri, "main", false, origin).Body.Close()
	release()
	waitFor(t, "download stopped by the client", func() bool {
		return s.Cache.Get("main", origin, testFile) != nil
	})
}

func TestUpstreamErrors(t *testing.T) {
	for code, expected := range map[int]int{404: 404, 403: 502, 500: 502} {
		requests := atomic.Int64{}
		origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(code)
		})
		s, uri := newTestServer(t, &Config{
			Client:       ClientConfig{Retries: 1},
			Repositories: []*Repository{{Upstreams: []string{origin}}}})
		resp := request(t, uri, "main", false, origin)
		msg := body(t, resp)
		if resp.StatusCode != expected {
			t.Errorf("origin %d: unexpected code %d", code, resp.StatusCode)
		}
		if code != 404 && !strings.Contains(msg, fmt.Sprint(code)) {
			t.Errorf("origin %d: unexpected message %q", code, msg)
		}
		if s.Cache.Get("main", origin, testFile) != nil {
			t.Errorf("origin %d: error stored", code)
		}
		// The missing file isn't requested again.
		if n := requests.Load(); (code == 404) != (n == 1) {
			t.Errorf("origin %d: %d requests", code, n)
		}
	}
}

func TestUpstreamInterrupted(t *testing.T) {
	for _, length := range []string{"10", ""} {
		origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
			if length != "" {
				w.Header().Set("Content-Length", length)
			}
			io.WriteString(w, "first")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		})
		s, uri := newTestServer(t, &Config{Repositories: []*Repository{{Upstreams: []string{origin}}}})
		resp := request(t, uri, "main", false, origin)
		// The error could be received before the headers of the response.
		if data, err := io.ReadAll(resp.Body); err == nil && resp.StatusCode != 502 {
			t.Errorf("length %q: partial file %q without error", length, data)
		}
		if s.Cache.Get("main", origin, testFile) != nil {
			t.Error("partial file stored")
		}
	}
}

// The upstream is interrupted the first time and it's requested again: the
// client that received a part of the file must not receive mixed contents.
func TestUpstreamRestarted(t *testing.T) {
	requests := atomic.Int64{}
	received := make(chan struct{})
	origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		if requests.Add(1) == 1 {
			io.WriteString(w, "first")
			w.(http.Flusher).Flush()
			<-received
			panic(http.ErrAbortHandler)
		}
		io.WriteString(w, "0123456789")
	})
	s, uri := newTestServer(t, &Config{
		Client:       ClientConfig{Retries: 1},
		Repositories: []*Repository{{Upstreams: []string{origin}}}})
	resp := request(t, uri, "main", false, origin)
	buf := make([]byte, 5)
	io.ReadFull(resp.Body, buf)
	close(received)
	if data, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("unexpected response %q%q", buf, data)
	}
	waitFor(t, "file not stored", func() bool { return s.Cache.Get("main", origin, testFile) != nil })
	if v := body(t, request(t, uri, "main", false, origin)); v != "0123456789" {
		t.Errorf("unexpected file %q", v)
	}
}

func TestTarget(t *testing.T) {
	path := atomic.Value{}
	mirror := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		io.WriteString(w, "mirror")
	})
	_, uri := newTestServer(t, &Config{Repositories: []*Repository{
		{Name: "named", Upstreams: []string{"https://cdn.invalid/named"}, Target: mirror + "/n/"},
		// Repository identified only by the url
		{Upstreams: []string{"https://*.cdn.invalid/repos"}, Target: mirror + "/m"},
	}})
	for _, test := range []struct{ name, upstream, path string }{
		{"named", "https://cdn.invalid/named", "/n/" + testFile},
		{"other", "https://a.cdn.invalid/repos/x/y", "/m/x/y/" + testFile},
	} {
		if v := body(t, request(t, uri, test.name, false, test.upstream)); v != "mirror" {
			t.Errorf("%s: unexpected content %q", test.name, v)
		}
		if path.Load() != test.path {
			t.Errorf("%s: unexpected path %s", test.name, path.Load())
		}
	}
	if resp := request(t, uri, "other", false, "https://cdn.invalid/named"); resp.StatusCode != 403 {
		t.Errorf("upstream not configured: %d", resp.StatusCode)
	}
}

func TestPassive(t *testing.T) {
	requests := atomic.Int64{}
	origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, "content")
	})
	_, uri := newTestServer(t, &Config{Mode: ModePassive,
		Repositories: []*Repository{{Upstreams: []string{origin}}}})

	resp := request(t, uri, "main", false, origin)
	if resp.StatusCode != 404 || resp.Header.Get(repeater.HeaderCache) != repeater.CacheAbsent {
		t.Errorf("file not loaded: unexpected response %v", resp)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("file requested to the upstream by a client: %d", n)
	}
	if resp = request(t, uri, "main", true, origin); resp.StatusCode != 200 {
		t.Errorf("prefetch: unexpected code %d", resp.StatusCode)
	}
	if v := body(t, request(t, uri, "main", false, origin)); v != "content" || requests.Load() != 1 {
		t.Errorf("unexpected content %q, requests %d", v, requests.Load())
	}
}

func TestUseClientUpstream(t *testing.T) {
	origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "content") })
	for _, mode := range []string{ModePassive, ModeActive} {
		for _, enable := range []bool{false, true} {
			_, uri := newTestServer(t, &Config{Mode: mode, UseClientUpstream: enable,
				Repositories: []*Repository{{Name: "main", Upstreams: []string{origin + "/main"}}}})
			code := 403
			if enable {
				code = 200
			}
			// After the prefetch the file is available also in mode passive.
			for _, prefetch := range []bool{true, false} {
				if resp := request(t, uri, "other", prefetch, origin); resp.StatusCode != code {
					t.Errorf("%s %v, not configured: unexpected code %d", mode, enable, resp.StatusCode)
				}
				if resp := request(t, uri, "main", prefetch, origin+"/main"); resp.StatusCode != 200 {
					t.Errorf("%s %v, configured: unexpected code %d", mode, enable, resp.StatusCode)
				}
			}
		}
	}

	c := &Config{Tls: TlsConfig{Disable: true}}
	if err := c.Init(); err == nil {
		t.Error("config without repositories accepted")
	}
}

func TestCacheDirectories(t *testing.T) {
	origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) })
	s, uri := newTestServer(t, &Config{Repositories: []*Repository{{Upstreams: []string{origin}}}})

	// The same file with the same and with different repositories.
	for i := 0; i < 2; i++ {
		for _, test := range []struct{ name, path string }{
			{"main", "/a"}, {"main", "/b"}, {"devel", "/a"}, {"../../out", "/a"}, {"..", "/a"}, {"", "/a"},
		} {
			v := body(t, request(t, uri, test.name, false, origin+test.path))
			if v != test.path+"/"+testFile {
				t.Errorf("%s %s: unexpected content %q", test.name, test.path, v)
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(s.Config.CacheDir, "repositories/*/*/"+testFile))
	if len(files) != 6 {
		t.Errorf("unexpected files %v", files)
	}
	if n, err := s.Cache.Gc(s.Config); n != 0 || err != nil {
		t.Errorf("unexpected gc %d: %v", n, err)
	}

	// Repository removed from the config.
	s.Config.Repositories[0].Upstreams = []string{origin + "/b"}
	if n, err := s.Cache.Gc(s.Config); n != 5 || err != nil {
		t.Errorf("unexpected gc %d: %v", n, err)
	}
	dirs, _ := os.ReadDir(filepath.Join(s.Config.CacheDir, "repositories"))
	if len(dirs) != 1 {
		t.Errorf("unexpected directories %v", dirs)
	}
}

func TestAcl(t *testing.T) {
	acl := Acl{
		{Action: AclDeny, Networks: []string{"10.0.0.13"}},
		{Action: AclAllow, Networks: []string{"10.0.0.0/8", "fd00::/8"}, Operations: []string{OpDownload}},
		{Action: AclAllow, Networks: []string{"10.1.0.5"}},
	}
	if err := acl.Init(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		addr, op string
		permit   bool
	}{
		{"10.0.0.13:1", OpDownload, false},
		{"10.0.0.14:1", OpDownload, true},
		{"[::ffff:10.0.0.14]:1", OpDownload, true},
		{"[::ffff:10.0.0.13]:1", OpDownload, false},
		{"10.0.0.14:1", OpPrefetch, false},
		{"10.1.0.5:1", OpPrefetch, true},
		{"[fd00::1]:1", OpDownload, true},
		{"192.168.1.1:1", OpDownload, false},
	} {
		addr, err := remoteAddr(test.addr)
		if err != nil {
			t.Fatal(err)
		}
		if acl.Permit(addr, test.op) != test.permit {
			t.Errorf("%s %s: expected %v", test.addr, test.op, test.permit)
		}
	}
	if !(Acl{}).Permit(netip.MustParseAddr("1.1.1.1"), OpDownload) {
		t.Error("empty acl")
	}
	for _, r := range []*AclRule{
		{Action: "permit", Networks: []string{"all"}},
		{Action: AclAllow},
		{Action: AclAllow, Networks: []string{"10.0.0.5/8"}},
		{Action: AclAllow, Networks: []string{"myhost"}},
		{Action: AclAllow, Networks: []string{"all"}, Operations: []string{"get"}},
	} {
		if err := (Acl{r}).Init(); err == nil {
			t.Errorf("rule %v accepted", r)
		}
	}
}

func TestAclRequests(t *testing.T) {
	origin := newOrigin(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "content") })
	local := []string{"127.0.0.0/8"}
	for name, test := range map[string]struct {
		global, repo       Acl
		download, prefetch int
	}{
		"other network": {Acl{{Action: AclAllow, Networks: []string{"10.0.0.0/8"}}}, nil, 403, 403},
		"only download": {Acl{{Action: AclAllow, Networks: local, Operations: []string{OpDownload}}}, nil, 200, 403},
		"repository":    {Acl{{Action: AclAllow, Networks: []string{"all"}}}, Acl{{Action: AclDeny, Networks: local}}, 403, 403},
		"permitted":     {nil, Acl{{Action: AclAllow, Networks: local}}, 200, 200},
	} {
		_, uri := newTestServer(t, &Config{Acl: test.global,
			Repositories: []*Repository{{Upstreams: []string{origin}, Acl: test.repo}}})
		for prefetch, code := range map[bool]int{false: test.download, true: test.prefetch} {
			resp := request(t, uri, "main", prefetch, origin)
			if resp.StatusCode != code {
				t.Errorf("%s, prefetch %v: unexpected code %d", name, prefetch, resp.StatusCode)
			}
		}
	}
}

func TestIdleTimeout(t *testing.T) {
	requests := atomic.Int64{}
	origin, _ := slowOrigin(t, &requests)
	_, uri := newTestServer(t, &Config{Client: ClientConfig{IdleTimeout: 1},
		Repositories: []*Repository{{Upstreams: []string{origin}}}})
	resp := request(t, uri, "main", false, origin)
	start := time.Now()
	_, err := io.ReadAll(resp.Body)
	if err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("blocked upstream not detected: %v", err)
	}
	if errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("unexpected error %v", err)
	}
}

func TestPermitRedirect(t *testing.T) {
	c := &Config{Tls: TlsConfig{Disable: true}, Repositories: []*Repository{
		{Upstreams: []string{"https://cdn.org/repo"}, Target: "https://mirror.org/repo"}}}
	if err := c.Init(); err != nil {
		t.Fatal(err)
	}
	for uri, permit := range map[string]bool{
		"https://cdn.org/repo/a?sig=1": true, "https://mirror.org/repo/a": true,
		"https://mirror.org/other": false, "http://127.0.0.1/": false,
	} {
		u, _ := url.Parse(uri)
		if c.permitRedirect(u) != permit {
			t.Errorf("%s: expected %v", uri, permit)
		}
	}
}

func cleanRequest(t *testing.T, base, method, path, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, base+repeater.RepositoriesPath+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, body(t, resp)
}

func TestClean(t *testing.T) {
	s, uri := newTestServer(t, &Config{UseClientUpstream: true})
	// NOTE: The tokens require tls, not used by this test.
	files := []string{testFile, "repository.yaml", "tree.tar.zst",
		"compilertree.tar.zst", "repository.meta.yaml.tar.zst"}
	for _, name := range []string{"main", "main2", "a/b"} {
		for _, u := range []string{"https://a.org", "https://b.org"} {
			for _, file := range files {
				tmp, _ := s.Cache.tempFile()
				err := s.Cache.Store(&Entry{Repository: name, Source: u, Upstream: u,
					File: file, Fetched: time.Now()}, tmp)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	if code, _ := cleanRequest(t, uri, "DELETE", "main", ""); code != 403 {
		t.Errorf("operation enabled without tokens: %d", code)
	}
	s.Config.Auth.AdminTokens = []string{"admin"}
	s.Config.Auth.LoaderTokens = []string{"loader"}
	if code, _ := cleanRequest(t, uri, "DELETE", "main", "loader"); code != 401 {
		t.Errorf("wrong token accepted: %d", code)
	}

	for _, test := range []struct {
		method, path string
		removed      int
	}{
		{"POST", "main/flush", 8}, {"POST", "main/flush", 0},
		{"DELETE", "main", 2}, {"DELETE", "a%2Fb", 10}, {"DELETE", "missing", 0},
	} {
		code, msg := cleanRequest(t, uri, test.method, test.path, "admin")
		if code != 200 || !strings.Contains(msg, fmt.Sprintf(`"removed":%d}`, test.removed)) {
			t.Errorf("%s %s: unexpected answer %d %s", test.method, test.path, code, msg)
		}
		if test.path == "main/flush" && s.Cache.Get("main", "https://a.org", testFile) == nil {
			t.Error("package removed by the flush")
		}
	}
	for _, file := range files {
		if s.Cache.Get("main2", "https://a.org", file) == nil {
			t.Errorf("file %s of another repository removed", file)
		}
	}
	dirs, _ := os.ReadDir(filepath.Join(s.Config.CacheDir, "repositories"))
	if len(dirs) != 1 {
		t.Errorf("unexpected directories %v", dirs)
	}

	// All the repositories
	base := strings.TrimSuffix(repeater.RepositoriesPath, "/")
	for _, test := range []struct {
		method, path string
		removed      int
	}{{"POST", "/flush", 8}, {"DELETE", "", 2}} {
		req, _ := http.NewRequest(test.method, uri+base+test.path, nil)
		for token, code := range map[string]int{"loader": 401, "admin": 200} {
			// The order isn't relevant: only a request is permitted.
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			msg := body(t, resp)
			resp.Body.Close()
			if resp.StatusCode != code || (code == 200 &&
				strings.TrimSpace(msg) != fmt.Sprintf(`{"removed":%d}`, test.removed)) {
				t.Errorf("all %s: unexpected answer %d %s", test.method, resp.StatusCode, msg)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(s.Config.CacheDir, "repositories")); err != nil {
		t.Errorf("cache not usable after the purge: %v", err)
	}
}

// A download started before the purge must not restore the old file.
func TestPurgeInProgress(t *testing.T) {
	requests := atomic.Int64{}
	origin, release := slowOrigin(t, &requests)
	s, uri := newTestServer(t, &Config{Repositories: []*Repository{{Upstreams: []string{origin}}}})
	resp := request(t, uri, "main", false, origin)
	if _, err := s.PurgeRepository("main"); err != nil {
		t.Fatal(err)
	}
	release()
	if v := body(t, resp); v != "firstsecon" {
		t.Errorf("unexpected content %q", v)
	}
	time.Sleep(50 * time.Millisecond)
	if s.Cache.Get("main", origin, testFile) != nil {
		t.Error("file stored after the purge")
	}
	if v := body(t, request(t, uri, "main", false, origin)); v != "firstsecon" || requests.Load() != 2 {
		t.Errorf("unexpected new request %q (%d)", v, requests.Load())
	}
}
