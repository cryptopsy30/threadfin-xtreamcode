package imgcache

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultHTTPTimeout = 15 * time.Second
	defaultWorkerCount = 8
	maxImageBytes      = 25 << 20 // 25 MiB safety cap per logo image
	defaultUserAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

// Cache : Cache struct
type Cache struct {
	path     string
	cacheURL string
	caching  bool
	images   map[string]string
	byHash   map[string]string
	client   *http.Client
	Queue    []string
	Cache    []string
	Image    imageFunc
	sync.RWMutex
}

type imageFunc struct {
	GetURL  func(string, string, string, bool, int, string) string
	Caching func()
	Remove  func()
}

// New : New cache
func New(path, cacheURL string, caching bool) (c *Cache, err error) {
	if cacheURL != "" && !strings.HasSuffix(cacheURL, "/") {
		cacheURL += "/"
	}

	c = &Cache{
		path:     path,
		cacheURL: cacheURL,
		caching:  caching,
		images:   make(map[string]string),
		byHash:   make(map[string]string),
		client: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
		Queue: []string{},
		Cache: []string{},
	}

	c.Image.GetURL = func(src string, http_domain string, http_port string, force_https bool, https_port int, https_domain string) string {
		c.Lock()
		defer c.Unlock()

		src = strings.TrimSpace(src)
		if src == "" || !c.caching {
			return src
		}

		u, parseErr := url.Parse(src)
		if parseErr != nil || u.Host == "" {
			return src
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return src
		}

		// Avoid re-hashing URLs that already point to an image in this cache.
		if base := c.matchExistingCachedBaseLocked(src, u); base != "" {
			cachedURL, ok := c.images[base]
			if !ok {
				stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
				var h string
				if isHex32(stem) {
					h = stem
				}
				cachedURL = c.registerCachedFileLocked(h, base)
			}
			return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
		}

		hash := strToMD5(src)
		urlExt := validURLImageExt(u.Path)

		if baseName, ok := c.byHash[hash]; ok {
			if cachedURL, active := c.images[baseName]; active {
				return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
			}
			if c.fileExistsOnDisk(baseName) {
				cachedURL := c.registerCachedFileLocked(hash, baseName)
				return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
			}
			delete(c.byHash, hash)
			c.Cache = removeAllStringFromSlice(baseName, c.Cache)
		}

		if urlExt != "" {
			candidate := hash + urlExt
			if cachedURL, ok := c.images[candidate]; ok {
				c.byHash[hash] = candidate
				return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
			}
			if indexOfString(candidate, c.Cache) != -1 && c.fileExistsOnDisk(candidate) {
				cachedURL := c.registerCachedFileLocked(hash, candidate)
				return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
			}
		}

		if diskFile := c.findOnDiskByHash(hash, urlExt); diskFile != "" {
			cachedURL := c.registerCachedFileLocked(hash, diskFile)
			return c.rewriteCachedURL(cachedURL, http_domain, http_port, force_https, https_port, https_domain)
		}

		if indexOfString(src, c.Queue) == -1 {
			c.Queue = append(c.Queue, src)
		}

		return src
	}

	c.Image.Caching = func() {
		c.Lock()
		if !c.caching || len(c.Queue) == 0 {
			c.Unlock()
			return
		}
		seen := make(map[string]struct{}, len(c.Queue))
		pending := make([]string, 0, len(c.Queue))
		for _, raw := range c.Queue {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			if _, dup := seen[trimmed]; !dup {
				seen[trimmed] = struct{}{}
				pending = append(pending, trimmed)
			}
		}
		c.Unlock()

		if len(pending) == 0 {
			c.Lock()
			c.Queue = []string{}
			c.Unlock()
			return
		}

		workers := defaultWorkerCount
		if len(pending) < workers {
			workers = len(pending)
		}

		jobs := make(chan string, len(pending))
		for _, src := range pending {
			jobs <- src
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func() {
				defer wg.Done()
				for src := range jobs {
					hash, baseName, dlErr := c.downloadOne(src)

					c.Lock()
					if dlErr == nil {
						c.registerCachedFileLocked(hash, baseName)
					}
					c.Queue = removeAllStringFromSlice(src, c.Queue)
					c.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	c.Image.Remove = func() {
		c.Lock()
		defer c.Unlock()

		files, readErr := os.ReadDir(c.path)
		if readErr != nil {
			return
		}

		for _, file := range files {
			name := file.Name()
			switch c.caching {
			case true:
				if isTempCacheFile(name) {
					continue
				}
				if _, ok := c.images[name]; !ok {
					_ = os.RemoveAll(filepath.Join(c.path, name))
					c.Cache = removeAllStringFromSlice(name, c.Cache)
					stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
					if existing, exists := c.byHash[stem]; exists && existing == name {
						delete(c.byHash, stem)
					}
				}
			case false:
				_ = os.RemoveAll(filepath.Join(c.path, name))
			}
		}

		if !c.caching {
			c.images = make(map[string]string)
			c.byHash = make(map[string]string)
			c.Cache = []string{}
		}
	}

	files, err := os.ReadDir(c.path)
	if err != nil {
		return
	}

	for _, file := range files {
		if file.IsDir() {
			continue
		}
		name := file.Name()
		if isTempCacheFile(name) {
			_ = os.Remove(filepath.Join(c.path, name))
			continue
		}
		c.Cache = append(c.Cache, name)
		ext := filepath.Ext(name)
		stem := strings.ToLower(strings.TrimSuffix(name, ext))
		if isHex32(stem) && isValidImageExt(ext) {
			c.byHash[stem] = name
		}
	}

	return
}

func isTempCacheFile(name string) bool {
	return strings.HasPrefix(name, ".imgcache-") && strings.HasSuffix(name, ".tmp")
}

func (c *Cache) matchExistingCachedBaseLocked(src string, u *url.URL) string {
	if c.cacheURL != "" && strings.HasPrefix(src, c.cacheURL) {
		base := strings.TrimPrefix(src, c.cacheURL)
		if base != "" && !strings.ContainsAny(base, "/?#") {
			if _, ok := c.images[base]; ok {
				return base
			}
			if indexOfString(base, c.Cache) != -1 && c.fileExistsOnDisk(base) {
				return base
			}
		}
	}

	if u.RawQuery == "" && strings.HasPrefix(u.Path, "/images/") {
		base := strings.TrimPrefix(u.Path, "/images/")
		ext := filepath.Ext(base)
		stem := strings.ToLower(strings.TrimSuffix(base, ext))
		if !strings.Contains(base, "/") && isHex32(stem) && isValidImageExt(ext) {
			if _, ok := c.images[base]; ok {
				return base
			}
			if indexOfString(base, c.Cache) != -1 && c.fileExistsOnDisk(base) {
				return base
			}
		}
	}

	return ""
}

func (c *Cache) registerCachedFileLocked(hash, baseName string) string {
	fullURL := c.cacheURL + baseName
	c.images[baseName] = fullURL
	if hash != "" {
		c.byHash[hash] = baseName
	}
	if indexOfString(baseName, c.Cache) == -1 {
		c.Cache = append(c.Cache, baseName)
	}
	return fullURL
}

func (c *Cache) fileExistsOnDisk(baseName string) bool {
	info, err := os.Stat(filepath.Join(c.path, baseName))
	return err == nil && !info.IsDir()
}

func (c *Cache) findOnDiskByHash(hash, preferredExt string) string {
	if preferredExt != "" {
		cand := hash + preferredExt
		if c.fileExistsOnDisk(cand) {
			return cand
		}
	}
	for _, ext := range supportedImageExts {
		if ext == preferredExt {
			continue
		}
		cand := hash + ext
		if c.fileExistsOnDisk(cand) {
			return cand
		}
	}
	return ""
}

func formatHostPort(host, defaultPort string) string {
	host = strings.TrimSpace(host)
	defaultPort = strings.TrimSpace(defaultPort)
	if host == "" {
		return ""
	}
	// If host already specifies a valid host:port (including [::1]:8088), keep it as-is.
	if h, p, err := net.SplitHostPort(host); err == nil && h != "" && p != "" {
		return net.JoinHostPort(h, p)
	}
	// Strip surrounding brackets on bracketed IPv6 literals without a port (e.g. "[::1]").
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if defaultPort != "" {
		return net.JoinHostPort(host, defaultPort)
	}
	// Bare IPv6 literal without a port still requires brackets in URLs.
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return "[" + host + "]"
	}
	return host
}

func (c *Cache) rewriteCachedURL(cachedURL, httpDomain, httpPort string, forceHTTPS bool, httpsPort int, httpsDomain string) string {
	if c.caching && forceHTTPS {
		u, err := url.Parse(cachedURL)
		if err == nil {
			host := strings.TrimSpace(httpsDomain)
			if host == "" {
				host = u.Hostname()
			}
			var portStr string
			if httpsPort > 0 {
				portStr = strconv.Itoa(httpsPort)
			}
			authority := formatHostPort(host, portStr)
			if authority != "" {
				return fmt.Sprintf("https://%s%s", authority, u.Path)
			}
		}
	} else if c.caching && strings.TrimSpace(httpDomain) != "" {
		u, err := url.Parse(cachedURL)
		if err == nil {
			authority := formatHostPort(httpDomain, httpPort)
			if authority != "" {
				return fmt.Sprintf("http://%s%s", authority, u.Path)
			}
		}
	}
	return cachedURL
}

func (c *Cache) downloadOne(src string) (string, string, error) {
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("invalid image url: %q", src)
	}

	req, err := http.NewRequest(http.MethodGet, src, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", defaultUserAgent)

	resp, err := c.client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", "", fmt.Errorf("unexpected HTTP status: %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return "", "", err
	}
	if len(data) > maxImageBytes {
		return "", "", errors.New("image payload exceeds maximum allowed size")
	}

	urlExt := validURLImageExt(u.Path)
	if urlExt == "" && resp.Request != nil && resp.Request.URL != nil {
		urlExt = validURLImageExt(resp.Request.URL.Path)
	}

	ext, err := validateAndResolveExt(data, resp.Header.Get("Content-Type"), urlExt)
	if err != nil {
		return "", "", err
	}

	hash := strToMD5(src)
	baseName := hash + ext

	if err := os.MkdirAll(c.path, 0755); err != nil {
		return "", "", err
	}

	tmpFile, err := os.CreateTemp(c.path, ".imgcache-*.tmp")
	if err != nil {
		return "", "", err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	n, writeErr := tmpFile.Write(data)
	closeErr := tmpFile.Close()
	if writeErr != nil {
		return "", "", writeErr
	}
	if n != len(data) {
		return "", "", io.ErrShortWrite
	}
	if closeErr != nil {
		return "", "", closeErr
	}

	finalPath := filepath.Join(c.path, baseName)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return "", "", err
	}
	cleanupTmp = false

	return hash, baseName, nil
}
