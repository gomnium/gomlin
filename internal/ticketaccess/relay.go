// Package ticketaccess exposes authenticated reads for one developer session.
package ticketaccess

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type IssueReader interface {
	Ticket(context.Context, int64, int64) (issues.Ticket, error)
}

type Relay struct {
	Env       []string
	server    *http.Server
	gitConfig string
}

func (r *Relay) Close() {
	_ = r.server.Close()
	if r.gitConfig != "" {
		_ = os.Remove(r.gitConfig)
	}
}

// Only explicit read operations have routes. The caller supplies the upstream
// and project IDs. Requests cannot select an upstream URL or send it headers.
func Start(ctx context.Context, a config.DeveloperAccess, metadataDir, base, tokenFile string, project int64, reader IssueReader) (*Relay, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	host := listener.Addr().String()
	prefix := "/" + hex.EncodeToString(nonce)
	address := "http://" + host + prefix
	mux := http.NewServeMux()
	r := &Relay{}
	if a.ReadIssues {
		r.Env = append(r.Env, "GOMLIN_ISSUES_URL="+address+"/issues")
		mux.HandleFunc("GET "+prefix+"/issues/{iid}", func(w http.ResponseWriter, req *http.Request) {
			iid, err := strconv.ParseInt(req.PathValue("iid"), 10, 64)
			if err != nil || iid < 1 {
				http.NotFound(w, req)
				return
			}
			ticket, err := reader.Ticket(req.Context(), project, iid)
			if err != nil {
				http.Error(w, "Issue read failed", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(ticket)
		})
	}
	client := &http.Client{Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var gitConfig strings.Builder
	for i, mirror := range a.GitMirrors {
		path := fmt.Sprintf("/git/%d", i)
		upstream := strings.TrimRight(base, "/") + "/" + mirror.Project + ".git"
		fmt.Fprintf(&gitConfig, "[url %q]\n\tinsteadOf = %q\n\tinsteadOf = %q\n", address+path, mirror.Source, mirror.Source+".git")
		mux.HandleFunc("GET "+prefix+path+"/info/refs", func(w http.ResponseWriter, req *http.Request) {
			if req.URL.RawQuery != "service=git-upload-pack" {
				http.Error(w, "only fetch is available", http.StatusForbidden)
				return
			}
			serveGit(w, req, client, upstream+"/info/refs?service=git-upload-pack", tokenFile)
		})
		mux.HandleFunc("POST "+prefix+path+"/git-upload-pack", func(w http.ResponseWriter, req *http.Request) {
			if req.Header.Get("Content-Type") != "application/x-git-upload-pack-request" {
				http.Error(w, "expected Git fetch", http.StatusUnsupportedMediaType)
				return
			}
			serveGit(w, req, client, upstream+"/git-upload-pack", tokenFile)
		})
	}
	if gitConfig.Len() > 0 {
		f, err := os.CreateTemp(metadataDir, "gomlin-fetch-*.gitconfig")
		if err != nil {
			_ = listener.Close()
			return nil, err
		}
		_, writeErr := io.WriteString(f, gitConfig.String())
		if err := errors.Join(writeErr, f.Close()); err != nil {
			_ = listener.Close()
			_ = os.Remove(f.Name())
			return nil, err
		}
		r.gitConfig = f.Name()
		r.Env = append(r.Env, "GIT_CONFIG_GLOBAL="+f.Name())
	}
	r.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 3 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Host != host || req.Header.Get("Origin") != "" {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			mux.ServeHTTP(w, req)
		})}
	go r.server.Serve(listener)
	return r, nil
}

func serveGit(w http.ResponseWriter, req *http.Request, client *http.Client, upstream, tokenFile string) {
	var body io.Reader
	if req.Method == http.MethodPost {
		body = http.MaxBytesReader(w, req.Body, 16<<20)
	}
	out, err := http.NewRequestWithContext(req.Context(), req.Method, upstream, body)
	if err != nil {
		http.Error(w, "invalid upstream", http.StatusBadGateway)
		return
	}
	token, err := config.Secret(tokenFile)
	if err != nil {
		http.Error(w, "Git credential unavailable", http.StatusBadGateway)
		return
	}
	out.SetBasicAuth("oauth2", token)
	if req.Method == http.MethodPost {
		out.Header.Set("Content-Type", "application/x-git-upload-pack-request")
		out.ContentLength = req.ContentLength
	}
	if req.Header.Get("Git-Protocol") == "version=2" {
		out.Header.Set("Git-Protocol", "version=2")
	}
	resp, err := client.Do(out)
	if err != nil {
		http.Error(w, "Git fetch unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		http.Error(w, "Git fetch failed", status)
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	_, _ = io.Copy(w, resp.Body)
}
