/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package client

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/macaroni-os/anise/anise-repeaters/pkg/server"
	"github.com/macaroni-os/anise/pkg/config"
	"github.com/macaroni-os/anise/pkg/repeater"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

const repeaterTestPkg = "a-test-1.0+1.package.tar.zst"

// repeaterTest contains an origin with a repeater in front of it.
type repeaterTest struct {
	t        *testing.T
	origin   *httptest.Server
	repeater *httptest.Server
	cfg      config.AniseRepeater
	srv      *server.Server

	mutex sync.Mutex
	files map[string]string
	// Requests received by the origin from anise and from the repeater.
	direct, proxied atomic.Int64
	// Headers received by the repeater.
	headers http.Header
	// Status of the last file supplied by the repeater.
	status atomic.Value
	// Used to replace the files supplied by the repeater.
	tamper string
}

func newRepeaterTest(t *testing.T, custom func(c *server.Config)) *repeaterTest {
	t.Helper()
	rt := &repeaterTest{t: t, files: map[string]string{
		repeaterTestPkg: "package", "repository.yaml": "repository"}}

	rt.origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() == "anise-repeater" {
			rt.proxied.Add(1)
		} else {
			rt.direct.Add(1)
		}
		rt.mutex.Lock()
		defer rt.mutex.Unlock()
		if strings.HasPrefix(r.URL.Path, "/redirect/") {
			http.Redirect(w, r, "/private/"+filepath.Base(r.URL.Path), http.StatusFound)
			return
		}
		content, ok := rt.files[filepath.Base(r.URL.Path)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, content)
	}))
	t.Cleanup(rt.origin.Close)

	dir := t.TempDir()
	cert, key := filepath.Join(dir, "r.crt"), filepath.Join(dir, "r.key")
	fingerprint, err := repeater.GenerateCert(cert, key, []string{"127.0.0.1"}, 1)
	if err != nil {
		t.Fatal(err)
	}

	scfg := &server.Config{
		CacheDir: filepath.Join(dir, "cache"),
		Tls:      server.TlsConfig{Cert: cert, Key: key},
		Repositories: []*server.Repository{{
			Upstreams: []string{rt.origin.URL + "/repo", rt.origin.URL + "/redirect"},
		}},
	}
	if custom != nil {
		custom(scfg)
	}
	if err = scfg.Init(); err != nil {
		t.Fatal(err)
	}
	rt.srv, err = server.NewServer(scfg)
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig, err := rt.srv.TlsConfig()
	if err != nil {
		t.Fatal(err)
	}

	handler := rt.srv.Handler()
	rt.repeater = httptest.NewUnstartedServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			rt.mutex.Lock()
			rt.headers = r.Header.Clone()
			rt.mutex.Unlock()
			if rt.tamper != "" {
				fmt.Fprint(w, rt.tamper)
				return
			}
			// NOTE: deferred because an interrupted response uses panic.
			defer func() { rt.status.Store(w.Header().Get(repeater.HeaderCache)) }()
			handler.ServeHTTP(w, r)
		}))
	rt.repeater.TLS = tlsConfig
	rt.repeater.StartTLS()
	t.Cleanup(rt.repeater.Close)

	rt.cfg = config.AniseRepeater{
		Name: "test", Enable: true, Url: rt.repeater.URL,
		Repositories: []string{"*"},
		Tls:          config.AniseRepeaterTls{Fingerprint: fingerprint},
	}
	return rt
}

// client returns a new client with an empty packages cache.
func (rt *repeaterTest) client(path string) *HttpClient {
	c := newHttpTestClient(rt.t, []string{rt.origin.URL + path},
		map[string]string{"token": "secret"})
	c.Config.Repeaters = []config.AniseRepeater{rt.cfg}
	return c
}

func (rt *repeaterTest) download(path, content string) error {
	a := artifact.NewPackageArtifact(repeaterTestPkg)
	if content != "" {
		a.Checksums = artifact.Checksums{
			"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(content)))}
	}
	c := rt.client(path)
	err := c.DownloadArtifact(a, "test")
	if err == nil && content != "" {
		data, _ := os.ReadFile(a.CachePath)
		if string(data) != content {
			rt.t.Errorf("unexpected content %q", data)
		}
	}
	return err
}

// check compares and resets the requests received by the origin.
func (rt *repeaterTest) check(step string, direct, proxied int64) {
	rt.t.Helper()
	d, p := rt.direct.Swap(0), rt.proxied.Swap(0)
	if d != direct || p != proxied {
		rt.t.Errorf("%s: origin requests direct %d (expected %d), from the repeater %d (expected %d)",
			step, d, direct, p, proxied)
	}
}

func TestRepeaterCache(t *testing.T) {
	rt := newRepeaterTest(t, nil)
	for i, proxied := range []int64{1, 0} {
		if err := rt.download("/repo", "package"); err != nil {
			t.Fatal(err)
		}
		rt.check(fmt.Sprintf("download %d", i), 0, proxied)
	}
	if v := rt.headers.Get("Authorization"); v != "" {
		t.Errorf("credentials of the repository sent to the repeater: %s", v)
	}
	if v := rt.headers.Get(repeater.HeaderUpstream); v != rt.origin.URL+"/repo" {
		t.Errorf("unexpected upstream %s", v)
	}
}

func TestRepeaterParallelRequests(t *testing.T) {
	rt := newRepeaterTest(t, nil)
	wg := sync.WaitGroup{}
	for i := 0; i < 8; i++ {
		c := rt.client("/repo")
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := artifact.NewPackageArtifact(repeaterTestPkg)
			a.Checksums = artifact.Checksums{
				"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("package")))}
			if err := c.DownloadArtifact(a, "test"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	rt.check("parallel", 0, 1)
}

func TestRepeaterIdentity(t *testing.T) {
	other := filepath.Join(t.TempDir(), "o")
	otherPin, err := repeater.GenerateCert(other+".crt", other+".key", []string{"127.0.0.1"}, 1)
	if err != nil {
		t.Fatal(err)
	}

	for name, test := range map[string]struct {
		tls  func(rt *repeaterTest) config.AniseRepeaterTls
		used bool
	}{
		"fingerprint": {func(rt *repeaterTest) config.AniseRepeaterTls {
			return rt.cfg.Tls
		}, true},
		"CA": {func(rt *repeaterTest) config.AniseRepeaterTls {
			return config.AniseRepeaterTls{CA: rt.srv.Config.Tls.Cert}
		}, true},
		"other fingerprint": {func(rt *repeaterTest) config.AniseRepeaterTls {
			return config.AniseRepeaterTls{Fingerprint: otherPin}
		}, false},
		"valid CA and other fingerprint": {func(rt *repeaterTest) config.AniseRepeaterTls {
			return config.AniseRepeaterTls{CA: rt.srv.Config.Tls.Cert, Fingerprint: otherPin}
		}, false},
		"system CAs": {func(rt *repeaterTest) config.AniseRepeaterTls {
			return config.AniseRepeaterTls{}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			// The global env must not disable the check of the repeater.
			t.Setenv("INSECURE", "1")
			rt := newRepeaterTest(t, nil)
			rt.cfg.Tls = test.tls(rt)
			rt.cfg.Token = "mytoken"
			if err := rt.download("/repo", "package"); err != nil {
				t.Fatal(err)
			}
			if test.used {
				rt.check(name, 0, 1)
			} else {
				rt.check(name, 1, 0)
				if rt.headers != nil {
					t.Error("request sent to a repeater not identified")
				}
			}
		})
	}
}

// newClientCert creates a CA and a client certificate signed by it.
func newClientCert(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, kind string, der []byte) string {
		p := filepath.Join(dir, name)
		data := pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	client := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "client"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	caDer, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, client, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDer, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return write("ca.crt", "CERTIFICATE", caDer),
		write("client.crt", "CERTIFICATE", der), write("client.key", "PRIVATE KEY", keyDer)
}

func TestRepeaterClientCert(t *testing.T) {
	ca, cert, key := newClientCert(t)
	rt := newRepeaterTest(t, func(c *server.Config) { c.Tls.ClientCA = ca })
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("without certificate", 1, 0)
	if rt.headers != nil {
		t.Error("client without certificate accepted")
	}

	rt.cfg.Tls.Cert, rt.cfg.Tls.Key = cert, key
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("with certificate", 0, 1)
}

func TestRepeaterToken(t *testing.T) {
	for token, used := range map[string]bool{"good": true, "bad": false, "": false} {
		rt := newRepeaterTest(t, func(c *server.Config) { c.Auth.Tokens = []string{"good"} })
		rt.cfg.Token = token
		if err := rt.download("/repo", "package"); err != nil {
			t.Fatal(err)
		}
		if used {
			rt.check("token "+token, 0, 1)
		} else {
			rt.check("token "+token, 1, 0)
		}
	}
}

func TestRepeaterTampered(t *testing.T) {
	rt := newRepeaterTest(t, nil)
	rt.tamper = "evil"
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("tampered", 1, 0)
}

func TestRepeaterValidation(t *testing.T) {
	for _, test := range []struct {
		validation      string
		direct, proxied int64
	}{
		{"strict", 2, 0}, {"relaxed", 0, 2},
	} {
		rt := newRepeaterTest(t, nil)
		rt.cfg.Validation = test.validation
		if _, err := rt.client("/repo").DownloadFile("repository.yaml"); err != nil {
			t.Fatal(err)
		}
		// Package without checksums
		if err := rt.download("/repo", ""); err != nil {
			t.Fatal(err)
		}
		rt.check(test.validation, test.direct, test.proxied)
	}
}

func TestRepeaterOnlyPackages(t *testing.T) {
	const tree, extra = "tree.tar.zst", "foo-1.0" + artifact.ExtraMetadataSuffix + ".zstd"

	for _, test := range []struct {
		validation   string
		onlyPackages bool
		// Files expected from the repeater.
		repository, tree, pkg, pkgNoSum, extra, extraNoSum bool
	}{
		{"strict", false, false, true, true, false, true, false},
		{"strict", true, false, false, true, false, true, false},
		{"relaxed", false, true, true, true, true, true, true},
		{"relaxed", true, false, false, true, false, true, false},
	} {
		rt := newRepeaterTest(t, nil)
		rt.files[tree], rt.files[extra] = "tree", "extra"
		rt.cfg.Validation = test.validation
		rt.cfg.OnlyPackages = test.onlyPackages

		check := func(name string, repeater bool, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			step := fmt.Sprintf("%s only_packages=%v %s", test.validation, test.onlyPackages, name)
			if repeater {
				rt.check(step, 0, 1)
			} else {
				rt.check(step, 1, 0)
			}
		}

		c := rt.client("/repo")
		_, err := c.DownloadFile("repository.yaml")
		check("repository.yaml", test.repository, err)
		_, err = c.DownloadFileWithChecksums(tree, artifact.Checksums{
			"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("tree")))})
		check("tree", test.tree, err)
		check("package", test.pkg, rt.download("/repo", "package"))
		_, err = c.DownloadFileWithChecksums(extra, artifact.Checksums{
			"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte("extra")))})
		check("extra metadata", test.extra, err)

		// Remove the files from the cache of the repeater.
		if _, err = rt.srv.PurgeAll(); err != nil {
			t.Fatal(err)
		}
		check("package without checksum", test.pkgNoSum, rt.download("/repo", ""))
		_, err = c.DownloadFile(extra)
		check("extra metadata without checksum", test.extraNoSum, err)
	}
}

func TestRepeaterNotPermitted(t *testing.T) {
	// Upstream not permitted by the repeater
	rt := newRepeaterTest(t, nil)
	if err := rt.download("/other", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("upstream", 1, 0)

	// Redirect to an upstream not permitted: the repeater receives only
	// the redirect, anise follows it.
	if err := rt.download("/redirect", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("redirect", 2, 1)

	// Repository not defined for the repeater
	rt.headers = nil
	rt.cfg.Repositories = []string{"other-*"}
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("repository", 1, 0)
	if rt.headers != nil {
		t.Error("repository not defined sent to the repeater")
	}
}

func TestRepeaterPassive(t *testing.T) {
	rt := newRepeaterTest(t, func(c *server.Config) {
		c.Mode = server.ModePassive
		c.Auth.LoaderTokens = []string{"loader"}
	})
	// Not in the cache: anise uses the url of the repository.
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("not loaded", 1, 0)
	if v := rt.status.Load(); v != repeater.CacheAbsent {
		t.Errorf("unexpected status %v", v)
	}

	req := &repeater.Request{Repository: "test", File: repeaterTestPkg,
		Upstreams: []string{rt.origin.URL + "/repo"}}
	for _, token := range []string{"", "loader"} {
		cfg := rt.cfg
		cfg.Token = token
		c, err := repeater.NewClient(&cfg, 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		status, err := c.Prefetch(req)
		if token == "" && err == nil {
			t.Error("prefetch permitted without token")
		}
		if token != "" && (err != nil || status != repeater.CacheMiss) {
			t.Errorf("unexpected prefetch result %s: %v", status, err)
		}
	}
	rt.check("prefetch", 0, 1)

	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("loaded", 0, 0)
}

func TestRepeaterTtl(t *testing.T) {
	rt := newRepeaterTest(t, func(c *server.Config) { c.Repositories[0].Ttl = "300ms" })
	steps := func(step string, proxied int64) {
		t.Helper()
		if err := rt.download("/repo", "package"); err != nil {
			t.Fatal(err)
		}
		rt.check(step, 0, proxied)
	}
	steps("first", 1)
	steps("not expired", 0)
	time.Sleep(350 * time.Millisecond)
	steps("expired", 1)

	// The upstream isn't available: use the expired file with the
	// expected checksum.
	time.Sleep(350 * time.Millisecond)
	rt.mutex.Lock()
	delete(rt.files, repeaterTestPkg)
	rt.mutex.Unlock()
	steps("stale", 1)

	n, err := rt.srv.Cache.Gc(rt.srv.Config)
	if err != nil || n != 1 {
		t.Errorf("unexpected result of the gc %d: %v", n, err)
	}
	dirs, _ := os.ReadDir(filepath.Join(rt.srv.Config.CacheDir, "repositories"))
	if len(dirs) != 0 {
		t.Errorf("%d directories not removed", len(dirs))
	}
}

func TestRepeaterUpdatedFile(t *testing.T) {
	rt := newRepeaterTest(t, nil)
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("first", 0, 1)

	// The package is been replaced: the file in cache isn't used.
	rt.mutex.Lock()
	rt.files[repeaterTestPkg] = "rebuilt"
	rt.mutex.Unlock()
	if err := rt.download("/repo", "rebuilt"); err != nil {
		t.Fatal(err)
	}
	// Just retrieved: the repeater doesn't request it again.
	rt.check("rebuilt", 1, 0)
}

func TestRepeaterDown(t *testing.T) {
	rt := newRepeaterTest(t, nil)
	rt.repeater.Close()
	if err := rt.download("/repo", "package"); err != nil {
		t.Fatal(err)
	}
	rt.check("down", 1, 0)
}
