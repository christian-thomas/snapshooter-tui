// Package api is a client for the parts of the SnapShooter API the TUI needs.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Recipe             string `json:"recipe"`
	LastRanAt          string `json:"last_ran_at"`
	LatestBackupStatus string `json:"latest_backup_status"`
	// Raw, so an unexpected shape here cannot stop the job list from loading.
	RawSchedule json.RawMessage `json:"schedule"`
}

// Interval returns how often the job's active schedule runs, or zero when none is active.
func (job Job) Interval() time.Duration {
	var schedules []struct {
		Status        string  `json:"status"`
		Frequency     float64 `json:"frequency"`
		FrequencyMode string  `json:"frequency_mode"`
	}
	_ = json.Unmarshal(job.RawSchedule, &schedules)
	for _, schedule := range schedules {
		unit := map[string]time.Duration{"hour": time.Hour, "minute": time.Minute}[schedule.FrequencyMode]
		if schedule.Status == "active" && schedule.Frequency > 0 && unit > 0 {
			return time.Duration(schedule.Frequency * float64(unit))
		}
	}
	return 0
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
	if err := client.do(ctx, http.MethodPost, endpoint, nil, &result); err != nil {
		return nil, err
	}
	return result.Data, nil
}

// StartBackup asks SnapShooter to run the job now and returns the new backup's ID.
func (client *Client) StartBackup(ctx context.Context, jobID string) (string, error) {
	// The docs do not show whether the response is wrapped in "data", so accept both.
	var result struct {
		BackupID string `json:"backup_id"`
		Data     struct {
			BackupID string `json:"backup_id"`
		} `json:"data"`
	}
	endpoint := fmt.Sprintf("%s/jobs/%s/backups/start", client.BaseURL, url.PathEscape(jobID))
	// The API rejects the request unless every tag is present.
	tags := map[string]bool{"is_manual": true, "is_hourly": false, "is_daily": false, "is_weekly": false, "is_monthly": false}
	if err := client.do(ctx, http.MethodPost, endpoint, tags, &result); err != nil {
		return "", err
	}
	if result.BackupID == "" {
		result.BackupID = result.Data.BackupID
	}
	if result.BackupID == "" {
		return "", errors.New("SnapShooter started the backup but returned no backup ID")
	}
	return result.BackupID, nil
}

func (client *Client) Backup(ctx context.Context, backupID string) (Backup, error) {
	var result struct {
		Data Backup `json:"data"`
	}
	endpoint := fmt.Sprintf("%s/backups/%s", client.BaseURL, url.PathEscape(backupID))
	return result.Data, client.do(ctx, http.MethodGet, endpoint, nil, &result)
}

func list[T any](ctx context.Context, client *Client, path string, query url.Values) ([]T, error) {
	var all []T
	next := fmt.Sprintf("%s%s?%s", client.BaseURL, path, query.Encode())
	// shortcut: stops at maxPages (2,000 items); raise it if a job ever holds more completed backups.
	for pageCount := 0; next != "" && pageCount < maxPages; pageCount++ {
		var result struct {
			Data  []T             `json:"data"`
			Links json.RawMessage `json:"links"`
		}
		if err := client.do(ctx, http.MethodGet, next, nil, &result); err != nil {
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

func (client *Client) do(ctx context.Context, method string, endpoint string, payload any, into any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+client.Token)
	request.Header.Set("Accept", "application/json")
	response, err := client.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var failure struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(content, &failure)
		if failure.Message == "" {
			failure.Message = http.StatusText(response.StatusCode)
		}
		return &Error{Status: response.StatusCode, Message: failure.Message}
	}
	return json.Unmarshal(content, into)
}
