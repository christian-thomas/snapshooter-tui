package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testClient(test *testing.T, handler http.HandlerFunc) *Client {
	server := httptest.NewServer(handler)
	test.Cleanup(server.Close)
	client := New("secret-token")
	client.BaseURL = server.URL
	return client
}

func TestBackupsFollowsNextLinkAndKeepsFilters(test *testing.T) {
	var client *Client
	client = testClient(test, func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer secret-token" {
			test.Errorf("missing bearer token")
		}
		if request.URL.Query().Get("status") != "completed" {
			test.Errorf("status filter lost on %s", request.URL)
		}
		if request.URL.Query().Get("page") == "2" {
			fmt.Fprint(writer, `{"data":[{"id":"second","tags":{"daily":1,"monthly":0}}],"links":{},"meta":{}}`)
			return
		}
		fmt.Fprintf(writer, `{"data":[{"id":"first","encryption_key":null,"tags":{"daily":true,"weekly":true},"files":[{"id":"file","name":"a/b/shop.sql.gz","size":"744 bytes"}]}],"links":{"next":"%s/jobs/job/backups?page=2"}}`, client.BaseURL)
	})

	backups, err := client.Backups(context.Background(), "job")
	if err != nil {
		test.Fatal(err)
	}
	if len(backups) != 2 || backups[0].ID != "first" || backups[1].ID != "second" {
		test.Fatalf("unexpected backups: %+v", backups)
	}
	if backups[0].Tags.String() != "daily weekly" || backups[1].Tags.String() != "daily" {
		test.Errorf("tags decoded wrongly: %q, %q", backups[0].Tags, backups[1].Tags)
	}
	if backups[0].EncryptionKey != "" || backups[0].Files[0].Name != "a/b/shop.sql.gz" {
		test.Errorf("backup fields decoded wrongly: %+v", backups[0])
	}
}

func TestNextLinkOnAnotherHostIsIgnored(test *testing.T) {
	requests := 0
	client := testClient(test, func(writer http.ResponseWriter, request *http.Request) {
		requests++
		fmt.Fprint(writer, `{"data":[{"id":"job"}],"links":{"next":"https://elsewhere.example/v1/jobs?page=2"}}`)
	})
	jobs, err := client.Jobs(context.Background())
	if err != nil || len(jobs) != 1 || requests != 1 {
		test.Fatalf("jobs=%v err=%v requests=%d", jobs, err, requests)
	}
}

func TestDownloadAndErrors(test *testing.T) {
	client := testClient(test, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/backups/gone/download" {
			writer.WriteHeader(http.StatusNotFound)
			fmt.Fprint(writer, `{"message":"Backup Not Found"}`)
			return
		}
		if request.Method != http.MethodPost {
			test.Errorf("download must POST, got %s", request.Method)
		}
		fmt.Fprint(writer, `{"data":{"shop.sql.gz":"https://storage.example/shop"}}`)
	})

	urls, err := client.Download(context.Background(), "backup")
	if err != nil || urls["shop.sql.gz"] != "https://storage.example/shop" {
		test.Fatalf("urls=%v err=%v", urls, err)
	}

	_, err = client.Download(context.Background(), "gone")
	var apiError *Error
	if !errors.As(err, &apiError) || apiError.Status != 404 || apiError.Message != "Backup Not Found" {
		test.Fatalf("unexpected error: %v", err)
	}
}
