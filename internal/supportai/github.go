package supportai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var repository = regexp.MustCompile(`^https://github\.com/([a-zA-Z0-9_-]+/[a-zA-Z0-9_][a-zA-Z0-9_.-]*)/?$`)
var revision = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]{0,127}$`)
var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)
var knowledgeFile = regexp.MustCompile(`(?i)\.(md|mdx|rst|txt|go|rs|swift|kt|java|js|jsx|ts|tsx|vue|dart|py|php|cs|cpp|html)$`)

func GitHub(ctx context.Context, tr http.RoundTripper, address, ref string, paths []string) (map[string]string, error) {
	m := repository.FindStringSubmatch(address)
	if m == nil || len(paths) < 1 || len(paths) > 12 {
		return nil, ErrRequest
	}
	repo := strings.TrimSuffix(m[1], ".git")
	if ref == "" {
		ref = "HEAD"
	}
	if !revision.MatchString(ref) || strings.Contains(ref, "..") || strings.Contains(ref, "//") {
		return nil, ErrRequest
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if len(p) > 300 || seen[p] || !knowledgeFile.MatchString(p) || strings.ContainsAny(p, "\\?#%\r\n\t") {
			return nil, ErrRequest
		}
		seen[p] = true
		for _, s := range strings.Split(p, "/") {
			if s == "" || strings.HasPrefix(s, ".") {
				return nil, ErrRequest
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	get := func(link string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", link, nil)
		if err != nil {
			return nil, ErrRequest
		}
		return load(tr, req, limit)
	}
	b, err := get("https://api.github.com/repos/"+repo+"/commits/"+url.PathEscape(ref), 4<<20)
	var c struct {
		SHA string `json:"sha"`
	}
	if err != nil || json.Unmarshal(b, &c) != nil || !commitID.MatchString(c.SHA) {
		return nil, ErrRequest
	}
	var out strings.Builder
	for _, p := range paths {
		b, err = get("https://raw.githubusercontent.com/"+repo+"/"+c.SHA+(&url.URL{Path: "/" + p}).EscapedPath(), 800000)
		if err != nil || strings.ContainsRune(string(b), 0) || strings.TrimSpace(string(b)) == "" {
			return nil, ErrRequest
		}
		out.WriteString("## 文件 · " + p + "\n\n")
		out.Write(b)
		out.WriteString("\n\n")
		if out.Len() > 800000 {
			return nil, ErrRequest
		}
	}
	return map[string]string{"name": repo, "body": strings.TrimSpace(out.String()), "source": "https://github.com/" + repo + "/tree/" + c.SHA}, nil
}
