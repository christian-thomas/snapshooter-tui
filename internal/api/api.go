// Package api is a client for the parts of the SnapShooter API the TUI needs.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxPages = 20

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(token string) *Client {
	return &Client{
		BaseURL: "https://api.snapshooter.com/v1",
		Token:   token,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

type Error struct {
	Status  int
	Message string
}

func (apiError *Error) Error() string {
	return fmt.Sprintf("SnapShooter API returned %d: %s", apiError.Status, apiError.Message)
}

// Flag decodes true/false and 1/0: the API uses both for backup tags.
type Flag bool

func (flag *Flag) UnmarshalJSON(data []byte) error {
	text := string(data)
	*flag = text == "true" || text == "1"
	return nil
}

type Tags struct {
	Manual  Flag `json:"manual"`
	Hourly  Flag `json:"hourly"`
	Daily   Flag `json:"daily"`
	Weekly  Flag `json:"weekly"`
	Monthly Flag `json:"monthly"`
}

func (tags Tags) String() string {
	var names []string
	flags := []Flag{tags.Manual, tags.Hourly, tags.Daily, tags.Weekly, tags.Monthly}
	for index, name := range []string{"manual", "hourly", "daily", "weekly", "monthly"} {
		if flags[index] {
			names = append(names, name)
		}
	}
	return strings.Join(names, " ")
}

type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size string `json:"size"`
}

type Backup struct {
	ID            string `json:"id"`
	JobID         string `json:"job_id"`
	Status        string `json:"status"`
	Tags          Tags   `json:"tags"`
	CreatedAt     string `json:"created_at"`
	EncryptionKey string `json:"encryption_key"`
	Files         []File `json:"files"`
}

type Job struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Recipe    string `json:"recipe"`
	LastRanAt string `json:"last_ran_at"`
}

func (client *Client) Jobs(ctx context.Context) ([]Job, error) {
	return list[Job](ctx, client, "/jobs", url.Values{"page_size": {"100"}, "sort": {"name"}})
}

func (client *Client) Backups(ctx context.Context, jobID string) ([]Backup, error) {
	query := url.Values{"page_size": {"100"}, "sort": {"-created_at"}, "status": {"completed"}}
	return list[Backup](ctx, client, fmt.Sprintf("/jobs/%s/backups", url.PathEscape(jobID)), query)
}

// Download returns presigned URLs keyed by file name. They expire, so fetch them promptly.
func (client *Client) Download(ctx context.Context, backupID string) (map[string]string, error) {
	var result struct {
		Data map[string]string `json:"data"`
	}
	endpoint := fmt.Sprintf("%s/backups/%s/download", client.BaseURL, url.PathEscape(backupID))
	if err := client.do(ctx, http.MethodPost, endpoint, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

func list[T any](ctx context.Context, client *Client, path string, query url.Values) ([]T, error) {
	var all []T
	next := fmt.Sprintf("%s%s?%s", client.BaseURL, path, query.Encode())
	// shortcut: the docs show no paging parameter, so this follows links.next and stops at maxPages. Revisit once a live response shows how paging works.
	for pageCount := 0; next != "" && pageCount < maxPages; pageCount++ {
		var result struct {
			Data  []T             `json:"data"`
			Links json.RawMessage `json:"links"`
		}
		if err := client.do(ctx, http.MethodGet, next, &result); err != nil {
			return nil, err
		}
		all = append(all, result.Data...)
		next = client.nextPage(result.Links, query)
	}
	return all, nil
}

func (client *Client) nextPage(rawLinks json.RawMessage, query url.Values) string {
	var links struct {
		Next string `json:"next"`
	}
	if json.Unmarshal(rawLinks, &links) != nil || !strings.HasPrefix(links.Next, client.BaseURL+"/") {
		return ""
	}
	parsed, err := url.Parse(links.Next)
	if err != nil {
		return ""
	}
	merged := parsed.Query()
	for key, values := range query {
		if !merged.Has(key) {
			merged[key] = values
		}
	}
	parsed.RawQuery = merged.Encode()
	return parsed.String()
}

func (client *Client) do(ctx context.Context, method string, endpoint string, into any) error {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+client.Token)
	request.Header.Set("Accept", "application/json")
	response, err := client.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var failure struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &failure)
		if failure.Message == "" {
			failure.Message = http.StatusText(response.StatusCode)
		}
		return &Error{Status: response.StatusCode, Message: failure.Message}
	}
	return json.Unmarshal(body, into)
}
