package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	url, token string
	http       *http.Client
}

func New(base, token string) (*Client, error) {
	u, e := url.Parse(base)
	if e != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || token == "" {
		return nil, errors.New("configure the server URL and operator token")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (net.ParseIP(u.Hostname()).IsLoopback() || u.Hostname() == "localhost")) {
		return nil, errors.New("remote API connections require HTTPS")
	}
	return &Client{strings.TrimRight(base, "/"), token, &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) JSON(ctx context.Context, method, path string, input, out any) error {
	var buf bytes.Buffer
	if input != nil {
		if e := json.NewEncoder(&buf).Encode(input); e != nil {
			return e
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, c.url+"/v1/"+path, &buf)
	if e != nil {
		return e
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, e := c.http.Do(req)
	if e != nil {
		return fmt.Errorf("cannot connect to Gomlin server: %w", e)
	}
	defer res.Body.Close()
	reader := io.LimitReader(res.Body, 8<<20)
	if res.StatusCode/100 != 2 {
		var v struct{ Error string }
		if json.NewDecoder(reader).Decode(&v) == nil && v.Error != "" {
			return errors.New(v.Error)
		}
		return fmt.Errorf("server returned %s", res.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(reader).Decode(out)
}
