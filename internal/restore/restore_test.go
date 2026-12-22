package restore

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleDump = "-- header\n" +
	"/*!40000 DROP DATABASE IF EXISTS `shop`*/;\n" +
	"CREATE DATABASE /*!32312 IF NOT EXISTS*/ `shop`;\n" +
	"USE `shop`;\n" +
	"CREATE TABLE `orders` (id int);\n"

func TestStripDatabaseStatements(test *testing.T) {
	longInsert := "INSERT INTO `orders` VALUES ('" + strings.Repeat("USE `x`; ", 20000) + "');\n"
	var output bytes.Buffer
	if err := stripDatabaseStatements(&output, strings.NewReader(sampleDump+longInsert+"no trailing newline")); err != nil {
		test.Fatal(err)
	}
	expected := "-- header\nCREATE TABLE `orders` (id int);\n" + longInsert + "no trailing newline\n"
	if output.String() != expected {
		test.Errorf("unexpected output (%d bytes, want %d): %.120q", output.Len(), len(expected), output.String())
	}
}

func TestValidate(test *testing.T) {
	local := Target{Host: "127.0.0.1", Port: "3306", User: "root", Database: "shop_copy"}
	if err := local.Validate(false); err != nil {
		test.Errorf("local target rejected: %v", err)
	}
	cases := map[string]Target{
		"injection":   {Host: "127.0.0.1", Port: "3306", User: "root", Database: "shop`; DROP DATABASE mysql"},
		"remote host": {Host: "db.example.com", Port: "3306", User: "root", Database: "shop"},
		"bad port":    {Host: "127.0.0.1", Port: "abc", User: "root", Database: "shop"},
		"no docker":   {Docker: true, User: "root", Database: "shop"},
	}
	for name, target := range cases {
		if target.Validate(false) == nil {
			test.Errorf("%s: expected an error", name)
		}
	}
	if err := cases["remote host"].Validate(true); err != nil {
		test.Errorf("--allow-remote should permit a remote host: %v", err)
	}
}

func TestRunDownloadsAndImports(test *testing.T) {
	directory := test.TempDir()
	// A stand-in for mysql: records its arguments, password and the SQL it is fed.
	script := "#!/bin/sh\necho \"$@\" >> \"$LOG/arguments\"\necho \"$MYSQL_PWD\" > \"$LOG/password\"\ncat >> \"$LOG/sql\"\n"
	fakeMysql := filepath.Join(directory, "mysql")
	if err := os.WriteFile(fakeMysql, []byte(script), 0o755); err != nil {
		test.Fatal(err)
	}
	test.Setenv("LOG", directory)
	original := mysqlBinary
	mysqlBinary = fakeMysql
	test.Cleanup(func() { mysqlBinary = original })

	var archive bytes.Buffer
	writer := gzip.NewWriter(&archive)
	fmt.Fprint(writer, sampleDump)
	writer.Close()
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Write(archive.Bytes())
	}))
	defer server.Close()

	target := Target{Host: "127.0.0.1", Port: "3306", User: "root", Password: "hunter2", Database: "shop_copy"}
	progress := &Progress{}
	if err := Run(context.Background(), server.URL, target, true, progress); err != nil {
		test.Fatal(err)
	}

	read := func(name string) string {
		content, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			test.Fatal(err)
		}
		return string(content)
	}
	if sql := read("sql"); sql != "-- header\nCREATE TABLE `orders` (id int);\n" {
		test.Errorf("imported SQL: %q", sql)
	}
	arguments := read("arguments")
	if !strings.Contains(arguments, "DROP DATABASE IF EXISTS `shop_copy`; CREATE DATABASE `shop_copy`") || !strings.HasSuffix(arguments, " shop_copy\n") {
		test.Errorf("arguments: %q", arguments)
	}
	if strings.Contains(arguments, "hunter2") || strings.TrimSpace(read("password")) != "hunter2" {
		test.Errorf("password must travel in MYSQL_PWD only")
	}
	if progress.Done.Load() != int64(archive.Len()) || !progress.Importing.Load() {
		test.Errorf("progress not recorded: %d of %d", progress.Done.Load(), archive.Len())
	}
	leftovers, _ := filepath.Glob(filepath.Join(os.TempDir(), "snaptui-*.sql.gz"))
	if len(leftovers) != 0 {
		test.Errorf("temp dump left behind: %v", leftovers)
	}
}

func TestDownloadErrorHidesPresignedURL(test *testing.T) {
	err := download(context.Background(), "http://127.0.0.1:1/dump?X-Amz-Signature=secret", &bytes.Buffer{}, &Progress{})
	if err == nil || strings.Contains(err.Error(), "secret") {
		test.Errorf("error leaks the link: %v", err)
	}
}

func TestSaveRefusesToOverwriteAndCleansUpFailures(test *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/missing" {
			response.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(response, "dump")
	}))
	defer server.Close()
	destination := filepath.Join(test.TempDir(), "shop.sql.gz")

	if err := Save(context.Background(), server.URL+"/missing", destination, &Progress{}); err == nil {
		test.Fatal("expected a failed download")
	}
	if _, err := os.Stat(destination); err == nil {
		test.Fatal("a failed download left a partial file")
	}
	if err := Save(context.Background(), server.URL, destination, &Progress{}); err != nil {
		test.Fatal(err)
	}
	if err := Save(context.Background(), server.URL+"/missing", destination, &Progress{}); err == nil || !strings.Contains(err.Error(), "already exists") {
		test.Fatalf("expected a refusal to overwrite, got %v", err)
	}
	if content, _ := os.ReadFile(destination); string(content) != "dump" {
		test.Errorf("the existing file was touched: %q", content)
	}
}
