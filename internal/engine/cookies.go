package engine

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// CookieInfo is a stored cookie as shown to the user.
type CookieInfo struct {
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	Expires  string `json:"expires,omitempty"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"httpOnly"`
}

// CookieJar is an in-memory jar that can also be listed and cleared, which
// net/http/cookiejar does not support.
type CookieJar struct {
	mu   sync.Mutex
	jar  *cookiejar.Jar
	seen map[string]CookieInfo
}

func NewCookieJar() *CookieJar {
	c := &CookieJar{}
	c.Clear()
	return c
}

func (c *CookieJar) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jar, _ = cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	c.seen = map[string]CookieInfo{}
}

func (c *CookieJar) Cookies(u *url.URL) []*http.Cookie {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jar.Cookies(u)
}

func (c *CookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jar.SetCookies(u, cookies)
	now := time.Now()
	for _, ck := range cookies {
		info := CookieInfo{Domain: strings.TrimPrefix(ck.Domain, "."), Path: ck.Path, Name: ck.Name, Value: ck.Value, Secure: ck.Secure, HTTPOnly: ck.HttpOnly}
		if info.Domain == "" {
			info.Domain = u.Hostname()
		}
		if info.Path == "" {
			info.Path = "/"
		}
		key := info.Domain + "\x00" + info.Path + "\x00" + info.Name
		expires := ck.Expires
		if ck.MaxAge > 0 {
			expires = now.Add(time.Duration(ck.MaxAge) * time.Second)
		}
		if ck.MaxAge < 0 || (!expires.IsZero() && expires.Before(now)) {
			delete(c.seen, key)
			continue
		}
		if !expires.IsZero() {
			info.Expires = expires.UTC().Format(time.RFC3339)
		}
		c.seen[key] = info
	}
}

// List returns live cookies ordered by domain, path and name.
func (c *CookieJar) List() []CookieInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]CookieInfo, 0, len(c.seen))
	now := time.Now().UTC().Format(time.RFC3339)
	for key, info := range c.seen {
		if info.Expires != "" && info.Expires <= now {
			delete(c.seen, key)
			continue
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return a.Domain+"\x00"+a.Path+"\x00"+a.Name < b.Domain+"\x00"+b.Path+"\x00"+b.Name
	})
	return out
}
