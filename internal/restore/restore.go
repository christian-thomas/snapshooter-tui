// Package restore downloads a gzipped SQL dump and imports it into a local MySQL.
package restore

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

var (
	mysqlBinary  = "mysql"
	dockerBinary = "docker"
	databaseName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	// These statements would send the import to the database named in the dump, not the chosen one.
	databaseStatements = [][]byte{[]byte("USE `"), []byte("CREATE DATABASE"), []byte("/*!40000 DROP DATABASE")}
)

type Target struct {
	Docker    bool   `json:"docker"`
	Container string `json:"container"`
	Host      string `json:"host"`
	Port      string `json:"port"`
	User      string `json:"user"`
	Password  string `json:"-"`
	Database  string `json:"-"`
}

type Progress struct {
	Done      atomic.Int64
	Total     atomic.Int64
	Importing atomic.Bool
}

func (target Target) Validate(allowRemote bool) error {
	if !databaseName.MatchString(target.Database) {
		return errors.New("database name may only contain letters, numbers and underscores")
	}
	if target.User == "" {
		return errors.New("user is required")
	}
	if target.Docker {
		if target.Container == "" {
			return errors.New("container is required")
		}
		return nil
	}
	if _, err := strconv.ParseUint(target.Port, 10, 16); err != nil {
		return errors.New("port must be a number")
	}
	local := target.Host == "localhost" || target.Host == "127.0.0.1" || target.Host == "::1"
	if !local && !allowRemote {
		return fmt.Errorf("%s is not this machine; start with --allow-remote to restore there", target.Host)
	}
	return nil
}

func (target Target) command(ctx context.Context, arguments ...string) *exec.Cmd {
	var command *exec.Cmd
	if target.Docker {
		dockerArguments := []string{"exec", "-i"}
		if target.Password != "" {
			dockerArguments = append(dockerArguments, "-e", "MYSQL_PWD")
		}
		dockerArguments = append(dockerArguments, target.Container, "mysql", "--user="+target.User)
		command = exec.CommandContext(ctx, dockerBinary, append(dockerArguments, arguments...)...)
	} else {
		mysqlArguments := []string{"--host=" + target.Host, "--port=" + target.Port, "--user=" + target.User}
		command = exec.CommandContext(ctx, mysqlBinary, append(mysqlArguments, arguments...)...)
	}
	command.Env = os.Environ()
	if target.Password != "" {
		// The environment keeps the password out of the process list.
		command.Env = append(command.Env, "MYSQL_PWD="+target.Password)
	}
	return command
}

func (target Target) run(ctx context.Context, arguments ...string) (string, error) {
	command := target.command(ctx, arguments...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return "", commandError(err, &stderr)
	}
	return string(output), nil
}

func commandError(err error, stderr *bytes.Buffer) error {
	if message := strings.TrimSpace(stderr.String()); message != "" {
		return errors.New(message)
	}
	return err
}

// Exists reports whether the target database is already there. Validate the target first.
func (target Target) Exists(ctx context.Context) (bool, error) {
	query := fmt.Sprintf("SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '%s'", target.Database)
	output, err := target.run(ctx, "--batch", "--skip-column-names", "--execute="+query)
	return strings.TrimSpace(output) != "", err
}

// Run downloads the dump and imports it, dropping the target database first when it exists.
func Run(ctx context.Context, downloadURL string, target Target, replace bool, progress *Progress) error {
	dump, err := os.CreateTemp("", "snaptui-*.sql.gz")
	if err != nil {
		return err
	}
	defer os.Remove(dump.Name())
	defer dump.Close()

	if err := download(ctx, downloadURL, dump, progress); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if _, err := dump.Seek(0, io.SeekStart); err != nil {
		return err
	}
	progress.Importing.Store(true)

	statement := fmt.Sprintf("CREATE DATABASE `%s`", target.Database)
	if replace {
		statement = fmt.Sprintf("DROP DATABASE IF EXISTS `%s`; %s", target.Database, statement)
	}
	if _, err := target.run(ctx, "--execute="+statement); err != nil {
		return fmt.Errorf("could not create database: %w", err)
	}
	if err := target.importDump(ctx, dump); err != nil {
		return fmt.Errorf("import failed: %w", err)
	}
	return nil
}

// Save downloads the dump to destination and refuses to overwrite an existing file.
func Save(ctx context.Context, downloadURL string, destination string, progress *Progress) error {
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists", destination)
	}
	if err != nil {
		return err
	}
	if err := download(ctx, downloadURL, file, progress); err != nil {
		file.Close()
		os.Remove(destination)
		return fmt.Errorf("download failed: %w", err)
	}
	return file.Close()
}

func download(ctx context.Context, downloadURL string, destination io.Writer, progress *Progress) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return errors.New("invalid download link")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		// url.Error prints the presigned URL, which is a credential.
		var urlError *url.Error
		if errors.As(err, &urlError) {
			return urlError.Err
		}
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("storage returned %s", response.Status)
	}
	progress.Total.Store(response.ContentLength)
	_, err = io.Copy(destination, io.TeeReader(response.Body, progressWriter{progress}))
	return err
}

type progressWriter struct{ progress *Progress }

func (writer progressWriter) Write(chunk []byte) (int, error) {
	writer.progress.Done.Add(int64(len(chunk)))
	return len(chunk), nil
}

func (target Target) importDump(ctx context.Context, compressed io.Reader) error {
	dump, err := gzip.NewReader(compressed)
	if err != nil {
		return fmt.Errorf("not a gzip file: %w", err)
	}
	command := target.command(ctx, target.Database)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdin, err := command.StdinPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	copyErr := stripDatabaseStatements(stdin, dump)
	stdin.Close()
	if err := command.Wait(); err != nil {
		return commandError(err, &stderr)
	}
	return copyErr
}

// stripDatabaseStatements copies a mysqldump, dropping the lines that pick or create a database.
func stripDatabaseStatements(destination io.Writer, source io.Reader) error {
	reader := bufio.NewReaderSize(source, 64<<10)
	lineStart, skipping := true, false
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if lineStart {
			skipping = false
			for _, statement := range databaseStatements {
				skipping = skipping || bytes.HasPrefix(chunk, statement)
			}
		}
		if !skipping {
			if !isPrefix {
				chunk = append(chunk, '\n')
			}
			if _, err := destination.Write(chunk); err != nil {
				return err
			}
		}
		lineStart = !isPrefix
	}
}

type Container struct {
	Name  string
	Image string
}

func Containers(ctx context.Context) ([]Container, error) {
	command := exec.CommandContext(ctx, dockerBinary, "ps", "--format", "{{.Names}}\t{{.Image}}")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, commandError(err, &stderr)
	}
	var containers []Container
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		name, image, found := strings.Cut(line, "\t")
		if found {
			containers = append(containers, Container{Name: name, Image: image})
		}
	}
	return containers, nil
}
