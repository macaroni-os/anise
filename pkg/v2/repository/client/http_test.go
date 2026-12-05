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
