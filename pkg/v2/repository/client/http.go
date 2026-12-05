/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package client

import (
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/macaroni-os/anise/pkg/config"
	fileHelper "github.com/macaroni-os/anise/pkg/helpers/file"
	. "github.com/macaroni-os/anise/pkg/logger"
	"github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	"github.com/pkg/errors"

	"github.com/geaaru/rest-guard/pkg/guard"
	"github.com/geaaru/rest-guard/pkg/specs"
	"github.com/schollz/progressbar/v3"
)

type HttpClient struct {
	Config     *config.AniseConfig
	Repository *config.AniseRepository

	// The rest-guard client and the service are shared between
	// all the downloads of the client (also in parallel).
	mutex   sync.Mutex
	rg      *guard.RestGuard
	service *specs.RestService
}

func NewHttpClient(r *config.AniseRepository) *HttpClient {
	return &HttpClient{Config: config.AniseCfg, Repository: r}
}

// MaxParallelDownloads returns the number of downloads that could be
// executed in parallel with the client.
func (c *HttpClient) MaxParallelDownloads() int {
	return c.Config.GetGeneral().GetClientMultiFetch()
}

// newRestGuard returns the rest-guard client and the service of the
// repository. They are created only the first time and then shared
// between all the downloads of the client.
func (c *HttpClient) newRestGuard() (*guard.RestGuard, *specs.RestService, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	if c.rg == nil {
		rg, service, err := c.createRestGuard()
		if err != nil {
			return nil, nil, err
		}
		c.rg = rg
		c.service = service
	}

	return c.rg, c.service, nil
}

// createRestGuard creates the rest-guard client with a node for every
// url of the repository. The retries are done in round-robin between
// the nodes and every node is tried at least one time. If defined
// client_rate_limit and client_rate_duration set the rate limiter
// of the service.
func (c *HttpClient) createRestGuard() (*guard.RestGuard, *specs.RestService, error) {
	multiFetch := c.Config.GetGeneral().GetClientMultiFetch()
	httpTimeout := c.Config.GetGeneral().ClientTimeout
	timeout := os.Getenv("HTTP_TIMEOUT")
	if timeout != "" {
		timeoutI, err := strconv.Atoi(timeout)
		if err == nil {
			httpTimeout = timeoutI
		}
	}

	cfg := specs.NewConfig()
	cfg.UserAgent = "anise"
	cfg.ReqsTimeout = httpTimeout
	if os.Getenv("INSECURE") == "1" {
		cfg.InsecureSkipVerify = true
	}
	// Permit a connection for every parallel download.
	if cfg.MaxConnsPerHost < multiFetch {
		cfg.MaxConnsPerHost = multiFetch
	}

	rg, err := guard.NewRestGuard(cfg)
	if err != nil {
		return nil, nil, err
	}

	service := specs.NewRestService(c.Repository.Name)
	for _, uri := range c.Repository.Urls {
		u, err := url.Parse(uri)
		if err != nil {
			Warning(fmt.Sprintf("Invalid url %s for repository %s: %s",
				uri, c.Repository.Name, err.Error()))
			continue
		}

		baseUrl := u.Host + u.Path
		if u.User != nil {
			baseUrl = u.User.String() + "@" + baseUrl
		}

		node := specs.NewRestNode(uri, baseUrl, u.Scheme == "https")
		node.Schema = u.Scheme
		service.AddNode(node)
	}

	if len(service.Nodes) == 0 {
		return nil, nil, fmt.Errorf("no valid urls for repository %s",
			c.Repository.Name)
	}
	service.Retries = c.Config.GetGeneral().ClientRetries
	if service.Retries < len(service.Nodes)-1 {
		service.Retries = len(service.Nodes) - 1
	}

	// Set the rate limiter of the service if enabled.
	if rateLimit := c.Config.GetGeneral().ClientRateLimit; rateLimit > 0 {
		err = c.setRateLimiter(service, rateLimit,
			c.Config.GetGeneral().ClientRateDuration)
		if err != nil {
			return nil, nil, err
		}
	}

	rg.AddService(service.GetName(), service)

	return rg, service, nil
}

// setRateLimiter sets the rate limiter of the service with a burst of
// rateLimit requests. Without rateDuration a new request is permitted
// every second, otherwise every rateDuration (for example "500ms").
func (c *HttpClient) setRateLimiter(service *specs.RestService,
	rateLimit int, rateDuration string) error {

	service.SetOption(specs.ServiceRateLimiter, strconv.Itoa(rateLimit))

	if rateDuration != "" {
		duration, err := time.ParseDuration(rateDuration)
		if err == nil && duration > 0 {
			return service.SetRateLimiterWithDuration(duration)
		}

		errMsg := "the duration must be greater than 0"
		if err != nil {
			errMsg = err.Error()
		}
		Warning(fmt.Sprintf(
			"[%s] Invalid client_rate_duration %s: %s. Using 1s.",
			c.Repository.Name, rateDuration, errMsg))
	}

	return service.SetRateLimiter()
}

// prepareTicket creates the ticket for the download of the file name.
func (c *HttpClient) prepareTicket(rg *guard.RestGuard,
	service *specs.RestService, name string) (*specs.RestTicket, error) {

	// TODO: Workaround for CDN77 object-store resource
	//       Need a better solution.
	if c.Config.GetGeneral().ClientEncodeURL {
		name = strings.ReplaceAll(name, "+", "%2B")
	}

	t := service.GetTicket()
	_, err := rg.CreateRequest(t, "GET", name)
	if err != nil {
		return nil, err
	}

	if val, ok := c.Repository.Authentication["token"]; ok {
		t.Request.Header.Set("Authorization", "token "+val)
	} else if val, ok := c.Repository.Authentication["basic"]; ok {
		t.Request.Header.Set("Authorization", "Basic "+val)
	}

	return t, nil
}

func (c *HttpClient) newProgressBar(size int64, msg string) *progressbar.ProgressBar {
	return progressbar.NewOptions64(
		size,
		progressbar.OptionSetDescription(
			Emojize(fmt.Sprintf("[green]:package:%s # [reset]",
				msg,
			))),
		progressbar.OptionEnableColorCodes(c.Config.GetLogging().Color),
		progressbar.OptionClearOnFinish(),
		progressbar.OptionShowBytes(true),
		progressbar.OptionShowCount(),
		progressbar.OptionSetPredictTime(true),
		progressbar.OptionFullWidth(),
		progressbar.OptionThrottle(300*time.Millisecond),
		progressbar.OptionSetTheme(progressbar.Theme{
			Saucer:        "[white]=[reset]",
			SaucerHead:    "[white]>[reset]",
			SaucerPadding: " ",
			BarStart:      "[",
			BarEnd:        "]",
		}),
	)
}

func Round(input float64) float64 {
	if input < 0 {
		return math.Ceil(input - 0.5)
	}
	return math.Floor(input + 0.5)
}

func (c *HttpClient) DownloadArtifact(a *artifact.PackageArtifact, msg string) error {
	artifactName := path.Base(a.Path)
	cacheFile := filepath.Join(
		c.Config.GetSystem().GetSystemPkgsCacheDirPath(),
		artifactName,
	)

	// Check if file is already in cache
	if fileHelper.Exists(cacheFile) {
		Debug("Use artifact", artifactName, "from cache.")
		a.CachePath = cacheFile
		return nil
	}

	err := fileHelper.EnsureDir(cacheFile)
	if err != nil {
		return errors.Wrapf(err, "could not create cache folder for %s", cacheFile)
	}

	rg, service, err := c.newRestGuard()
	if err != nil {
		return err
	}

	t, err := c.prepareTicket(rg, service, artifactName)
	if err != nil {
		return err
	}
	defer t.Rip()

	// Calculate on download the hashes available in the artifact.
	hashes := []string{}
	for _, h := range a.Checksums.VerificationHashes() {
		hashes = append(hashes, string(h))
	}
	if len(hashes) == 0 {
		hashes = append(hashes, string(artifact.SHA256))
	}

	var bar *progressbar.ProgressBar
	opts := &specs.DownloadOpts{
		Hashes: hashes,
		WriterCb: func(t *specs.RestTicket) (io.Writer, error) {
			bar = c.newProgressBar(t.Response.ContentLength, msg)
			return bar, nil
		},
	}

	// The file is renamed to the cache file only after the
	// verification of the checksums.
	partFile := cacheFile + ".part"

	Debug("Downloading artifact", artifactName, "from", c.Repository.Name)
	start := time.Now()
	artefact, err := rg.DoDownloadWithOpts(t, partFile, opts)
	if bar != nil {
		bar.Finish()
	}
	if err != nil {
		return errors.Wrapf(err, "Error on download artifact %s", artifactName)
	}

	sums := artifact.Checksums(artefact.Checksums)
	err = sums.Compare(a.Checksums)
	if err != nil {
		os.Remove(partFile)
		return errors.Wrapf(err, "Artifact integrity check failure for %s", artifactName)
	}

	err = os.Rename(partFile, cacheFile)
	if err != nil {
		os.Remove(partFile)
		return errors.Wrapf(err, "Error on move %s to %s", partFile, cacheFile)
	}

	elapsed := time.Since(start).Seconds()
	speed := float64(0)
	if elapsed > 0 {
		speed = (float64(artefact.Size) / 1024 / 1024) / elapsed
	}
	Debug("\nDownloaded", artifactName, "of",
		fmt.Sprintf("%.2f", (float64(artefact.Size)/1000)/1000), "MB (",
		fmt.Sprintf("%.2f", speed), "MiB/s )")

	a.CachePath = cacheFile
	a.SetDownloadChecksums(sums)

	return nil
}

func (c *HttpClient) DownloadFile(name string) (string, error) {
	rg, service, err := c.newRestGuard()
	if err != nil {
		return "", err
	}

	file, err := c.Config.GetSystem().TempFile("HttpClient")
	if err != nil {
		return "", err
	}
	file.Close()

	t, err := c.prepareTicket(rg, service, name)
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	defer t.Rip()

	Debug("Downloading", name, "from", c.Repository.Name)

	start := time.Now()
	artefact, err := rg.DoDownloadWithOpts(t, file.Name(),
		&specs.DownloadOpts{
			// The documents are verified by the caller.
			Hashes: []string{string(artifact.SHA256)},
		})
	if err != nil {
		os.Remove(file.Name())
		return "", errors.Wrapf(err, "Error on download file %s", name)
	}

	Debug("Downloaded", name, "of",
		fmt.Sprintf("%.2f", (float64(artefact.Size)/1000)/1000), "MB in",
		fmt.Sprintf("%.2f", time.Since(start).Seconds()), "s")

	return file.Name(), nil
}
