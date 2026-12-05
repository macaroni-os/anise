/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"fmt"
	"sync"
	"testing"
	"time"

	cfg "github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

// fakeClient records the number of downloads executed at the same time.
type fakeClient struct {
	parallel int
	fail     map[string]bool

	mutex      sync.Mutex
	running    int
	maxRunning int
	downloaded []string
}

func (c *fakeClient) DownloadArtifact(a *artifact.PackageArtifact, msg string) error {
	c.mutex.Lock()
	c.running++
	if c.running > c.maxRunning {
		c.maxRunning = c.running
	}
	c.mutex.Unlock()

	time.Sleep(20 * time.Millisecond)

	c.mutex.Lock()
	c.running--
	c.downloaded = append(c.downloaded, a.GetPackage().PackageName())
	c.mutex.Unlock()

	if c.fail[a.GetPackage().PackageName()] {
		return fmt.Errorf("download failed")
	}
	return nil
}

func (c *fakeClient) DownloadFile(name string) (string, error) {
	return "", fmt.Errorf("not implemented")
}

// sequentialClient doesn't implement MaxParallelDownloads.
type sequentialClient struct {
	fakeClient
}

type parallelFakeClient struct {
	fakeClient
}

func (c *parallelFakeClient) MaxParallelDownloads() int { return c.parallel }

func newDownloadJobs(n int) []*downloadJob {
	ans := []*downloadJob{}
	for i := 0; i < n; i++ {
		ans = append(ans, &downloadJob{
			idx: i,
			art: artifact.NewPackageArtifact(fmt.Sprintf("p%d.tar.zst", i)),
		})
		ans[i].art.Runtime = pkg.NewPackageWithCatThin("test", fmt.Sprintf("p%d", i), "1.0")
	}
	return ans
}

func TestDownloadJobs(t *testing.T) {
	m := NewArtifactsManager(cfg.NewAniseConfig(nil))

	t.Run("parallel downloads limited by the client", func(t *testing.T) {
		c := &parallelFakeClient{fakeClient{parallel: 3}}
		if !m.downloadJobs(c, newDownloadJobs(10), 10) {
			t.Fatal("expected success")
		}
		if len(c.downloaded) != 10 {
			t.Errorf("expected 10 downloads, got %d", len(c.downloaded))
		}
		if c.maxRunning != 3 {
			t.Errorf("expected 3 parallel downloads, got %d", c.maxRunning)
		}
	})

	t.Run("client without parallel downloads", func(t *testing.T) {
		c := &sequentialClient{}
		if !m.downloadJobs(c, newDownloadJobs(4), 4) {
			t.Fatal("expected success")
		}
		if c.maxRunning != 1 {
			t.Errorf("expected 1 parallel download, got %d", c.maxRunning)
		}
	})

	t.Run("a failed download doesn't stop the others", func(t *testing.T) {
		c := &parallelFakeClient{fakeClient{
			parallel: 2,
			fail:     map[string]bool{"test/p1": true},
		}}
		if m.downloadJobs(c, newDownloadJobs(5), 5) {
			t.Fatal("expected failure")
		}
		if len(c.downloaded) != 5 {
			t.Errorf("expected 5 downloads, got %d", len(c.downloaded))
		}
	})
}
