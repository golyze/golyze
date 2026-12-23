package scheduled

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// GitHub is a repository on GitHub.
type GitHub struct {
	API   string // such as https://api.github.com
	Repo  string // owner/name
	Token string
}

// FromEnv returns the repository of the workflow run, with the token in GH_TOKEN.
func FromEnv() (*GitHub, error) {
	g := &GitHub{API: cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com"), Repo: os.Getenv("GITHUB_REPOSITORY"), Token: os.Getenv("GH_TOKEN")}
	if g.Repo == "" || g.Token == "" {
		return nil, errors.New("set GITHUB_REPOSITORY and GH_TOKEN")
	}
	return g, nil
}

type existing struct {
	Number int
	Title  string
	Body   string
	State  string
	User   struct{ Login string }
	// PullRequest is there for a pull request, which the listing includes.
	PullRequest *struct{} `json:"pull_request"`
}

// notFound is the answer 404.
var errNotFound = errors.New("not found")

var client = &http.Client{Timeout: time.Minute}

func (g *GitHub) do(method, path string, send, receive any) error {
	var body io.Reader
	if send != nil {
		data, err := json.Marshal(send)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, g.API+"/repos/"+g.Repo+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+g.Token)
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	switch {
	case res.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s %s: %w", method, path, errNotFound)
	case res.StatusCode >= 300:
		return fmt.Errorf("%s %s: %s: %s", method, path, res.Status, Shorten(string(data), 500))
	case receive == nil:
		return nil
	}
	return json.Unmarshal(data, receive)
}

// issues lists the issues that author opened, newest first.
func (g *GitHub) issues() ([]existing, error) {
	const perPage = 100
	var all []existing
	for page := 1; ; page++ {
		var got []existing
		query := url.Values{"state": {"all"}, "creator": {author}, "per_page": {fmt.Sprint(perPage)}, "page": {fmt.Sprint(page)}}
		if err := g.do(http.MethodGet, "/issues?"+query.Encode(), nil, &got); err != nil {
			return nil, err
		}
		all = append(all, got...)
		if len(got) < perPage {
			return all, nil
		}
	}
}

func (g *GitHub) create(title, body string) (int, error) {
	var made existing
	err := g.do(http.MethodPost, "/issues", map[string]string{"title": title, "body": body, "type": "Task"}, &made)
	return made.Number, err
}

func (g *GitHub) edit(number int, fields map[string]string) error {
	return g.do(http.MethodPatch, fmt.Sprintf("/issues/%d", number), fields, nil)
}

func (g *GitHub) comment(number int, body string) error {
	return g.do(http.MethodPost, fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, nil)
}
