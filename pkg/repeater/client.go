/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package repeater

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/macaroni-os/anise/pkg/config"

	"github.com/geaaru/rest-guard/pkg/guard"
	"github.com/geaaru/rest-guard/pkg/specs"
)

// ErrDown is returned when the repeater isn't reachable or it isn't
// identified. The next requests of the process are not executed.
var ErrDown = errors.New("repeater not available")

// ErrNotCached is returned when the file isn't loaded in the repeater.
var ErrNotCached = errors.New("file not available in the cache of the repeater")

// Client retrieves the files from a repeater.
type Client struct {
	Repeater *config.AniseRepeater

	rg      *guard.RestGuard
	service *specs.RestService
	down    atomic.Bool
}

// Request describes a file of a repository.
type Request struct {
	Repository string
	Upstreams  []string
	File       string
	Checksums  map[string]string
}

type sharedClient struct {
	client *Client
	err    error
}

var (
	clientsMutex sync.Mutex
	clients      = map[*config.AniseRepeater]*sharedClient{}
)

// GetClient returns the client of the repeater shared by all the
// repositories. The bool is true only the first time.
func GetClient(r *config.AniseRepeater, conns, maxTime int) (*Client, bool, error) {
	clientsMutex.Lock()
	defer clientsMutex.Unlock()

	s, ok := clients[r]
	if !ok {
		s = &sharedClient{}
		s.client, s.err = NewClient(r, conns, maxTime)
		clients[r] = s
	}
	return s.client, !ok, s.err
}

// NewClient creates the client of the repeater with the max number of
// connections and the max seconds of a request.
func NewClient(r *config.AniseRepeater, conns, maxTime int) (*Client, error) {
	err := r.Validate()
	if err != nil {
		return nil, err
	}

	tlsConfig, err := clientTlsConfig(&r.Tls)
	if err != nil {
		return nil, err
	}

	cfg := specs.NewConfig()
	cfg.UserAgent = "anise"
	// The blocked connections are closed by the idle timeout.
	cfg.ReqsTimeout = maxTime
	cfg.DisableCompression = true
	if cfg.MaxConnsPerHost < conns {
		cfg.MaxConnsPerHost = conns
	}

	rg, err := guard.NewRestGuard(cfg)
	if err != nil {
		return nil, err
	}

	// NOTE: The env INSECURE is ignored for the repeaters.
	transport := rg.Client.Transport.(*http.Transport)
	transport.TLSClientConfig = tlsConfig
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.DialContext = DialIdleTimeout(5*time.Second,
		time.Duration(r.GetTimeout())*time.Second)
	// A redirect could move the request to a server not identified.
	rg.Client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirect not permitted")
	}

	u, _ := url.Parse(r.Url)
	node := specs.NewRestNode(r.Name, u.Host+u.Path, u.Scheme == "https")
	node.Schema = u.Scheme

	// The next attempt is done with the next repeater or with the
	// urls of the repository.
	service := specs.NewRestService("repeater-" + r.Name)
	service.Retries = 0
	service.AddNode(node)

	return &Client{Repeater: r, rg: rg, service: service}, nil
}

// Upstreams returns the urls of the repository to send to the repeater or
// an empty list if the repository doesn't use it. The credentials of the
// repository are never sent.
func (c *Client) Upstreams(name string, urls []string) []string {
	ans := []string{}
	if !c.Repeater.HasRepository(name) {
		return ans
	}
	for _, uri := range urls {
		u, err := url.Parse(uri)
		if err != nil {
			continue
		}
		u.User = nil
		n, err := NormalizeUpstream(u.String())
		if err == nil {
			ans = append(ans, n.String())
		}
	}
	return ans
}

func (c *Client) newTicket(method, path string, r *Request) (*specs.RestTicket, error) {
	if c.down.Load() {
		return nil, ErrDown
	}
	if !ValidFile(r.File) {
		return nil, fmt.Errorf("invalid file name %q", r.File)
	}

	t := c.service.GetTicket()
	_, err := c.rg.CreateRequest(t, method, path+url.PathEscape(r.File))
	if err != nil {
		return nil, err
	}

	t.Request.Header.Set(HeaderRepository, r.Repository)
	for _, u := range r.Upstreams {
		t.Request.Header.Add(HeaderUpstream, u)
	}
	if sums := FormatChecksums(r.Checksums); sums != "" {
		t.Request.Header.Set(HeaderChecksum, sums)
	}
	if c.Repeater.Token != "" {
		t.Request.Header.Set("Authorization", "Bearer "+c.Repeater.Token)
	}
	return t, nil
}

// checkError adds the reason received from the repeater to the error.
func (c *Client) checkError(t *specs.RestTicket, err error) error {
	if t.Response == nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() &&
			!strings.Contains(err.Error(), "dial") &&
			!strings.Contains(err.Error(), "handshake") {
			// Only this file could be slow.
			return err
		}
		c.down.Store(true)
		return fmt.Errorf("%w: %s", ErrDown, err.Error())
	}
	if t.Response.StatusCode == http.StatusNotFound &&
		t.Response.Header.Get(HeaderCache) == CacheAbsent {
		return ErrNotCached
	}
	if t.Response.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(t.Response.Body, 200))
		return fmt.Errorf("received response code %d: %s",
			t.Response.StatusCode, strings.TrimSpace(string(msg)))
	}
	return err
}

// Download retrieves the file. The checksums must be verified by the caller.
func (c *Client) Download(r *Request, file string,
	opts *specs.DownloadOpts) (*specs.RestArtefact, error) {

	t, err := c.newTicket("GET", FilesPath, r)
	if err != nil {
		return nil, err
	}
	defer t.Rip()

	ans, err := c.rg.DoDownloadWithOpts(t, file, opts)
	if err != nil {
		return nil, c.checkError(t, err)
	}
	return ans, nil
}

// Prefetch asks to the repeater to store the file in its cache and
// returns the status of the file.
func (c *Client) Prefetch(r *Request) (string, error) {
	t, err := c.newTicket("POST", PrefetchPath, r)
	if err != nil {
		return "", err
	}
	defer t.Rip()

	err = c.rg.Do(t)
	if err != nil {
		return "", c.checkError(t, err)
	}
	return t.Response.Header.Get(HeaderCache), nil
}

// FlushRepoVersion removes from the cache of the repeater the
// repository.yaml and the trees of the repository.
func (c *Client) FlushRepoVersion(name string) (int, error) {
	return c.cleanRepository("POST", name, "/flush")
}

// PurgeRepository removes from the cache of the repeater all the files
// of the repository.
func (c *Client) PurgeRepository(name string) (int, error) {
	return c.cleanRepository("DELETE", name, "")
}

// FlushAllRepoVersions executes FlushRepoVersion for all the repositories.
func (c *Client) FlushAllRepoVersions() (int, error) {
	return c.clean("POST", RepositoriesPath+"flush")
}

// PurgeAll removes all the files from the cache of the repeater.
func (c *Client) PurgeAll() (int, error) {
	return c.clean("DELETE", strings.TrimSuffix(RepositoriesPath, "/"))
}

func (c *Client) cleanRepository(method, name, suffix string) (int, error) {
	if name == "" || name == "." || name == ".." {
		return 0, fmt.Errorf("invalid repository name %q", name)
	}
	return c.clean(method, RepositoriesPath+url.PathEscape(name)+suffix)
}

func (c *Client) clean(method, path string) (int, error) {
	t := c.service.GetTicket()
	_, err := c.rg.CreateRequest(t, method, path)
	if err != nil {
		return 0, err
	}
	defer t.Rip()
	if c.Repeater.Token != "" {
		t.Request.Header.Set("Authorization", "Bearer "+c.Repeater.Token)
	}

	err = c.rg.Do(t)
	if err != nil {
		return 0, c.checkError(t, err)
	}
	ans := &CleanResult{}
	err = json.NewDecoder(t.Response.Body).Decode(ans)
	return ans.Removed, err
}
