package gitlab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMemberProjectsPreservesDiscoveryFiltersAcrossPages(t *testing.T) {
	var requests atomic.Int32
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/v4/projects" || r.Header.Get("PRIVATE-TOKEN") != "test-secret" {
			t.Errorf("unexpected discovery request %s %s", r.Method, r.URL.Path)
		}
		for key, value := range map[string]string{"membership": "true", "archived": "false", "min_access_level": "30", "order_by": "id", "sort": "asc", "per_page": "100"} {
			if got := r.URL.Query().Get(key); got != value {
				t.Errorf("filter %s=%q, want %q", key, got, value)
			}
		}
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprint(w, `[{"id":7,"path_with_namespace":"gomnium/gomlin","default_branch":"main","http_url_to_repo":"https://gitlab.example/gomnium/gomlin.git","archived":false}]`)
		case "2":
			w.Header().Set("X-Next-Page", "")
			fmt.Fprint(w, `[{"id":9,"path_with_namespace":"team/service","default_branch":"trunk","http_url_to_repo":"https://gitlab.example/team/service.git","archived":false}]`)
		default:
			t.Error("unexpected discovery page")
			http.Error(w, "unexpected page", http.StatusBadRequest)
		}
	})
	projects, err := c.MemberProjects(context.Background())
	if err != nil || len(projects) != 2 || requests.Load() != 2 {
		t.Fatalf("discovery: %+v, %v; requests=%d", projects, err, requests.Load())
	}
	if projects[0].ID != 7 || projects[0].DefaultBranch != "main" || projects[0].HTTPURL != "https://gitlab.example/gomnium/gomlin.git" || projects[1].PathWithNamespace != "team/service" {
		t.Fatalf("discovery lost project identity: %+v", projects)
	}
}

func TestMemberProjectsRejectsExcessivePaginationWithoutPartialDiscovery(t *testing.T) {
	var requests atomic.Int32
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("X-Next-Page", "101")
		fmt.Fprint(w, `[{"id":7}]`)
	})
	projects, err := c.MemberProjects(context.Background())
	if err == nil || len(projects) != 0 || requests.Load() != 1 {
		t.Fatalf("excessive pagination returned partial discovery: %+v %v requests=%d", projects, err, requests.Load())
	}
}

func repositoryFilePayload(content []byte, filePath string) map[string]any {
	digest := sha256.Sum256(content)
	return map[string]any{
		"file_path": filePath, "encoding": "base64", "size": len(content),
		"content": base64.StdEncoding.EncodeToString(content), "content_sha256": hex.EncodeToString(digest[:]),
		"blob_id": strings.Repeat("a", 40), "commit_id": strings.Repeat("b", 40),
	}
}

func TestRepositoryFileEscapesPathAndRefAndReturnsDecodedConfig(t *testing.T) {
	content := []byte("{\"enabled\":true}\n")
	filePath, ref := "config/agent #1.json", "release/config+v1"
	metadata := repositoryFilePayload(content, filePath)
	// GitLab may wrap base64 content with CR/LF; decoded bytes stay exact.
	encoded := metadata["content"].(string)
	metadata["content"] = encoded[:8] + "\r\n" + encoded[8:]
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/v4/projects/7/repository/files/config%2Fagent%20%231.json" || r.URL.Query().Get("ref") != ref {
			t.Errorf("incorrect file request %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("PRIVATE-TOKEN") != "test-secret" {
			t.Error("repository file request omitted authentication")
		}
		if err := json.NewEncoder(w).Encode(metadata); err != nil {
			t.Error(err)
		}
	})
	file, err := c.RepositoryFile(context.Background(), 7, filePath, ref)
	if err != nil || !bytes.Equal(file.Content, content) || file.BlobID != strings.Repeat("a", 40) || file.CommitID != strings.Repeat("b", 40) {
		t.Fatalf("decoded file: %+v, %v", file, err)
	}
}

func TestRepositoryFileRejectsIncompleteInconsistentOrOversizedContent(t *testing.T) {
	tests := []struct {
		name string
		edit func(map[string]any)
	}{
		{"wrong-path", func(m map[string]any) { m["file_path"] = "other.json" }},
		{"wrong-encoding", func(m map[string]any) { m["encoding"] = "text" }},
		{"missing-size", func(m map[string]any) { delete(m, "size") }},
		{"negative-size", func(m map[string]any) { m["size"] = -1 }},
		{"wrong-size", func(m map[string]any) { m["size"] = 1 }},
		{"oversized-size", func(m map[string]any) { m["size"] = maxRepositoryFileBytes + 1 }},
		{"missing-content", func(m map[string]any) { delete(m, "content") }},
		{"invalid-base64", func(m map[string]any) { m["content"] = "secret%%%" }},
		{"invalid-pad-bits", func(m map[string]any) { m["content"] = "Zh=="; m["size"] = 1 }},
		{"oversized-encoded", func(m map[string]any) {
			m["content"] = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), maxRepositoryFileBytes+1))
		}},
		{"excessive-line-breaks", func(m map[string]any) { m["content"] = strings.Repeat("\n", 3*maxRepositoryFileBytes) }},
		{"missing-blob", func(m map[string]any) { delete(m, "blob_id") }},
		{"invalid-commit", func(m map[string]any) { m["commit_id"] = "not-an-immutable-commit" }},
		{"checksum-mismatch", func(m map[string]any) { m["content_sha256"] = strings.Repeat("0", 64) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			metadata := repositoryFilePayload([]byte("{}\n"), ".gomlin.json")
			tc.edit(metadata)
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewEncoder(w).Encode(metadata); err != nil {
					t.Error(err)
				}
			})
			file, err := c.RepositoryFile(context.Background(), 7, ".gomlin.json", "main")
			if err == nil || len(file.Content) != 0 {
				t.Fatalf("invalid file was accepted: %d bytes, %v", len(file.Content), err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("file content escaped into an error")
			}
		})
	}
}

func TestRepositoryFileAllowsExactLimitAndPinsImmutableRef(t *testing.T) {
	content := bytes.Repeat([]byte("x"), maxRepositoryFileBytes)
	metadata := repositoryFilePayload(content, ".gomlin.json")
	c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(metadata); err != nil {
			t.Error(err)
		}
	})
	file, err := c.RepositoryFile(context.Background(), 7, ".gomlin.json", strings.Repeat("b", 40))
	if err != nil || !bytes.Equal(file.Content, content) {
		t.Fatalf("valid boundary-sized pinned content rejected: %d bytes %v", len(file.Content), err)
	}
	if _, err = c.RepositoryFile(context.Background(), 7, ".gomlin.json", strings.Repeat("c", 40)); err == nil {
		t.Fatal("file from a different immutable commit accepted")
	}
}

func TestRepositoryFileDistinguishesAbsentOptInFromAccessErrors(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var requests atomic.Int32
			c, _ := clientFor(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				http.Error(w, "test-secret must stay out of logs", status)
			})
			_, err := c.RepositoryFile(context.Background(), 7, ".gomlin.json", "main")
			if err == nil || IsNotFound(err) != (status == http.StatusNotFound) || requests.Load() != 1 || strings.Contains(err.Error(), "test-secret") {
				t.Fatalf("missing vs forbidden distinction lost: %v requests=%d", err, requests.Load())
			}
		})
	}
}
