package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/danieldin95/lightstar/pkg/schema"
)

// Client talks to the LightStar REST API with a session cookie, the same way
// the web UI does.
type Client struct {
	Base     string
	User     string
	Password string
	Token    string // Bearer token; when set no session login is performed
	Insecure bool
	Timeout  time.Duration
	http     *http.Client
	logged   bool
	host     string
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

func (c *Client) call(method, path string, body interface{}) ([]byte, error) {
	var reader io.Reader
	var contentType string
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
		contentType = "application/json"
	}
	var output bytes.Buffer
	err := c.request(method, path, reader, contentType, &output)
	return output.Bytes(), err
}

func (c *Client) request(method, path string, body io.Reader, contentType string, output io.Writer) error {
	if c.Token == "" && !c.logged {
		if err := c.Login(); err != nil {
			return fmt.Errorf("login: %w", err)
		}
	}
	if c.host != "" && strings.HasPrefix(path, "/api/") &&
		path != "/api/zone" && !strings.HasPrefix(path, "/api/audit") {
		path = "/host/" + url.PathEscape(c.host) + path
	}
	req, err := http.NewRequest(method, c.Base+path, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	_, err = io.Copy(output, resp.Body)
	return err
}

// Get returns the raw body of an authenticated request.
func (c *Client) Get(path string) ([]byte, error) {
	return c.call(http.MethodGet, path, nil)
}

func (c *Client) Put(path string) ([]byte, error) {
	return c.call(http.MethodPut, path, nil)
}

// PutJSON sends a JSON body with PUT.
func (c *Client) PutJSON(path string, body interface{}) ([]byte, error) {
	return c.call(http.MethodPut, path, body)
}

func (c *Client) Post(path string, body interface{}) ([]byte, error) {
	return c.call(http.MethodPost, path, body)
}

func (c *Client) Delete(path string) ([]byte, error) {
	return c.call(http.MethodDelete, path, nil)
}

func (c *Client) upload(path, filename string) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected a regular file", filename)
	}
	var header, output bytes.Buffer
	form := multipart.NewWriter(&header)
	if _, err := form.CreateFormFile("file", filepath.Base(filename)); err != nil {
		return nil, err
	}
	headerSize := header.Len()
	if err := form.Close(); err != nil {
		return nil, err
	}
	data := header.Bytes()
	body := io.MultiReader(bytes.NewReader(data[:headerSize]), file, bytes.NewReader(data[headerSize:]))
	err = c.request(http.MethodPost, path, body, form.FormDataContentType(), &output)
	return output.Bytes(), err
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
		Hostname  string `json:"hostname"`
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
	Source   string `json:"source,omitempty"`
	Size     string `json:"size,omitempty"`
	SizeUnit string `json:"sizeUnit,omitempty"`
}

type guestCreate struct {
	Name       string             `json:"name"`
	Family     string             `json:"family"`
	DataStore  string             `json:"datastore"`
	CpuMode    string             `json:"cpuMode"`
	MaxCpu     uint               `json:"maxCpu"`
	MaxMem     uint64             `json:"maxMem"`
	Boots      string             `json:"boots"`
	Start      string             `json:"start"`
	Disks      []guestDisk        `json:"disks,omitempty"`
	Interfaces []schema.Interface `json:"interfaces,omitempty"`
	Template   string             `json:"template,omitempty"`
	Clone      string             `json:"clone,omitempty"`
	Labels     map[string]string  `json:"labels,omitempty"`
	CloudInit  *schema.CloudInit  `json:"cloudInit,omitempty"`
}
