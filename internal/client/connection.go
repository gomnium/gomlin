package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Connection struct {
	Server    string
	TokenFile string
}

// ResolveConnection accepts settings in descending priority. A token
// associated with one endpoint must never be inherited by another.
func ResolveConnection(settings ...Connection) (Connection, error) {
	var out Connection
	for _, setting := range settings {
		if out.Server == "" {
			out.Server = setting.Server
		}
		if out.TokenFile == "" && (setting.Server == "" || sameEndpoint(out.Server, setting.Server)) {
			out.TokenFile = setting.TokenFile
		}
	}
	if out.Server != "" {
		if out.TokenFile != "" {
			return out, nil
		}
		u, err := url.Parse(out.Server)
		if err != nil || u.Scheme != "http" || !loopback(u.Hostname()) {
			return Connection{}, errors.New("specify the operator token file for this server with --token-file or GOMLIN_TOKEN_FILE")
		}
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return Connection{}, err
	}
	path := filepath.Join(dir, "gomlin", "server.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		legacy := filepath.Join(dir, "gomlin-v2", "server.json")
		if data, readErr := os.ReadFile(legacy); !errors.Is(readErr, os.ErrNotExist) {
			path, raw, err = legacy, data, readErr
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return Connection{}, fmt.Errorf("no local server config at %s; set server and token_file in client.json, set GOMLIN_URL and GOMLIN_TOKEN_FILE, or pass --server and --token-file", path)
	}
	if err != nil {
		return Connection{}, err
	}
	var local struct {
		Listen    string `json:"listen"`
		TokenFile string `json:"api_token_file"`
	}
	if err := json.Unmarshal(raw, &local); err != nil {
		return Connection{}, fmt.Errorf("%s: %w", path, err)
	}
	host, port, err := net.SplitHostPort(local.Listen)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number < 1 || number > 65535 || !loopback(host) {
		return Connection{}, fmt.Errorf("%s: local discovery needs a fixed loopback listen address; use the server's printed URL with --server and --token-file", path)
	}
	endpoint := "http://" + local.Listen
	if out.Server != "" && !sameEndpoint(out.Server, endpoint) {
		return Connection{}, errors.New("selected URL differs from the local server; supply its operator --token-file")
	}
	out.Server = endpoint
	if out.TokenFile == "" {
		if !filepath.IsAbs(local.TokenFile) {
			return Connection{}, fmt.Errorf("%s: api_token_file must be absolute", path)
		}
		out.TokenFile = local.TokenFile
	}
	return out, nil
}

func sameEndpoint(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func loopback(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }
