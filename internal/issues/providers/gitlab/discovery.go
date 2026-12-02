package gitlab

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
)

const maxRepositoryFileBytes = 64 << 10

// MemberProjects discovers unarchived projects where the authenticated bot has
// at least Developer access. Results retain the shared bounded pagination and
// same-origin request policy; repository opt-in is checked by the controller.
func (c *Client) MemberProjects(ctx context.Context) ([]Project, error) {
	return collection[Project](ctx, c, "/projects", url.Values{
		"membership":       {"true"},
		"archived":         {"false"},
		"min_access_level": {"30"},
		"order_by":         {"id"},
		"sort":             {"asc"},
	})
}

func fullObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// RepositoryFile reads a small repository config at a branch, tag, or commit.
// Use an immutable commit ref when tying opt-in to an approved protected head.
// The strict size check deliberately requires untranscoded content, such as a
// UTF-8 .gomlin.json; GitLab can transcode other text encodings in this API.
func (c *Client) RepositoryFile(ctx context.Context, pid int64, filePath, ref string) (RepositoryFile, error) {
	var result RepositoryFile
	if err := positiveIDs(pid); err != nil {
		return result, err
	}
	if filePath == "" || filePath == "." || path.IsAbs(filePath) || path.Clean(filePath) != filePath ||
		filePath == ".." || strings.HasPrefix(filePath, "../") || strings.ContainsAny(filePath, "\x00\r\n\\") {
		return result, errors.New("repository file path must be a clean relative path")
	}
	if strings.TrimSpace(ref) == "" || strings.ContainsAny(ref, "\x00\r\n") {
		return result, errors.New("repository file ref must be nonempty and contain no control delimiters")
	}
	var raw struct {
		FilePath      string  `json:"file_path"`
		Size          *int64  `json:"size"`
		Encoding      string  `json:"encoding"`
		Content       *string `json:"content"`
		ContentSHA256 string  `json:"content_sha256"`
		BlobID        string  `json:"blob_id"`
		CommitID      string  `json:"commit_id"`
	}
	_, err := c.request(ctx, http.MethodGet, projectPath(pid)+"/repository/files/"+url.PathEscape(filePath), url.Values{"ref": {ref}}, nil, &raw)
	if err != nil {
		return result, err
	}
	if raw.FilePath != filePath || raw.Encoding != "base64" || raw.Size == nil || raw.Content == nil ||
		!fullObjectID(raw.BlobID) || !fullObjectID(raw.CommitID) {
		return result, errors.New("GitLab repository file has missing or inconsistent metadata")
	}
	if *raw.Size < 0 || *raw.Size > maxRepositoryFileBytes {
		return result, errors.New("GitLab repository file exceeds the 64 KiB config limit")
	}
	if fullObjectID(ref) && !strings.EqualFold(ref, raw.CommitID) {
		return result, errors.New("GitLab repository file commit differs from the requested immutable ref")
	}
	// Standard base64 permits CR/LF line wrapping. Bound both the raw encoded
	// response and its compact form before allocating the decoded buffer.
	maxEncoded := base64.StdEncoding.EncodedLen(maxRepositoryFileBytes)
	if len(*raw.Content) > 2*maxEncoded {
		return result, errors.New("GitLab repository file encoded content exceeds its limit")
	}
	encoded := strings.ReplaceAll(strings.ReplaceAll(*raw.Content, "\r", ""), "\n", "")
	if len(encoded) > maxEncoded {
		return result, errors.New("GitLab repository file encoded content exceeds its limit")
	}
	content, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return result, errors.New("GitLab repository file content is not valid base64")
	}
	if len(content) > maxRepositoryFileBytes || int64(len(content)) != *raw.Size {
		return result, errors.New("GitLab repository file decoded size differs from its metadata")
	}
	if raw.ContentSHA256 != "" {
		digest := sha256.Sum256(content)
		if !strings.EqualFold(raw.ContentSHA256, hex.EncodeToString(digest[:])) {
			return result, errors.New("GitLab repository file checksum does not match its content")
		}
	}
	return RepositoryFile{Content: content, BlobID: strings.ToLower(raw.BlobID), CommitID: strings.ToLower(raw.CommitID)}, nil
}
