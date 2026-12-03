package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

// Client talks to the LightStar REST API with a session cookie, the same way
// the web UI does.
type Client struct {
	Base     string
	User     string
	Password string
	Insecure bool
	Timeout  time.Duration
	http     *http.Client
	logged   bool
}

func NewClient(base, user, password string, insecure bool, timeout time.Duration) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	// The session lives in a cookie, so every request has to share a jar.
	jar, _ := cookiejar.New(nil)
	return &Client{
		Base:     strings.TrimRight(base, "/"),
		User:     user,
		Password: password,
		Insecure: insecure,
		Timeout:  timeout,
		http: &http.Client{
			Timeout:   timeout,
			Transport: transport,
			Jar:       jar,
		},
	}
}

// Login opens a session; the API answers 200 even for a bad password, so the
// caller has to prove it with an authenticated request.
func (c *Client) Login() error {
	form := url.Values{}
	form.Set("name", c.User)
	form.Set("password", c.Password)
	resp, err := c.http.PostForm(c.Base+"/ui/login", form)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	c.logged = true
	return nil
}

func (c *Client) do(method, path string, body interface{}) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = strings.NewReader(string(data))
	}
	req, err := http.NewRequest(method, c.Base+path, reader)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return data, resp.StatusCode, nil
}

// Get returns the raw body of an authenticated request.
func (c *Client) Get(path string) ([]byte, error) {
	return c.call(http.MethodGet, path, nil)
}

func (c *Client) Put(path string) ([]byte, error) {
	return c.call(http.MethodPut, path, nil)
}

func (c *Client) Post(path string, body interface{}) ([]byte, error) {
	return c.call(http.MethodPost, path, body)
}

func (c *Client) Delete(path string) ([]byte, error) {
	return c.call(http.MethodDelete, path, nil)
}

func (c *Client) call(method, path string, body interface{}) ([]byte, error) {
	if !c.logged {
		if err := c.Login(); err != nil {
			return nil, fmt.Errorf("login: %w", err)
		}
	}
	data, status, err := c.do(method, path, body)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 400 {
			msg = msg[:400] + "..."
		}
		return nil, fmt.Errorf("%s %s: %s: %s", method, path, http.StatusText(status), msg)
	}
	return data, nil
}

// ---------------------------------------------------------------- payloads --

type Item struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	State      string `json:"state"`
	Bridge     string `json:"bridge"`
	Mode       string `json:"mode"`
	Address    string `json:"address"`
	Type       string `json:"type"`
	Source     string `json:"source"`
	MaxCpu     uint   `json:"maxCpu"`
	MaxMem     uint64 `json:"maxMem"`
	Capacity   uint64 `json:"capacity"`
	Allocation uint64 `json:"allocation"`
}

type list struct {
	Items []Item `json:"items"`
}

type hyperInfo struct {
	Version struct {
		Version string `json:"version"`
	} `json:"version"`
	User struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"user"`
	Hyper struct {
		Name      string `json:"name"`
		Host      string `json:"host"`
		CpuNum    uint   `json:"cpuNum"`
		CpuVendor string `json:"cpuVendor"`
		MemTotal  uint64 `json:"memTotal"`
	} `json:"hyper"`
}

type host struct {
	Name     string `json:"name"`
	Url      string `json:"url"`
	Username string `json:"username"`
}

type guestDisk struct {
	Size     string `json:"size,omitempty"`
	SizeUnit string `json:"sizeUnit,omitempty"`
}

type guestCreate struct {
	Name      string      `json:"name"`
	Family    string      `json:"family"`
	DataStore string      `json:"datastore"`
	CpuMode   string      `json:"cpuMode"`
	MaxCpu    uint        `json:"maxCpu"`
	MaxMem    uint64      `json:"maxMem"`
	Boots     string      `json:"boots"`
	Start     string      `json:"start"`
	Disks     []guestDisk `json:"disks,omitempty"`
}

type networkCreate struct {
	Name    string `json:"name"`
	Bridge  string `json:"bridge"`
	Mode    string `json:"mode,omitempty"`
	Address string `json:"address,omitempty"`
	Prefix  string `json:"prefix,omitempty"`
}

type datastoreCreate struct {
	Name string `json:"name"`
	Type string `json:"type"`
}
