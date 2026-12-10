package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunPrintsUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"-h"}, {"--help"}, {"help"}} {
		var out bytes.Buffer
		if err := run(context.Background(), args, &out, false); err != nil || !strings.HasPrefix(out.String(), "toss") {
			t.Errorf("%q: %v %q", args, err, out.String())
		}
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	dir := t.TempDir()
	file := fixtureFile(t, dir, "file.txt", nil)
	tests := map[string][]string{
		"too many folders":       {"receive", "a", "b"},
		"too many folders MCP":   {"mcp", "a", "b"},
		"two files":              {"a.txt", "b.txt"},
		"separator only":         {"--"},
		"empty name":             {""},
		"missing file":           {filepath.Join(dir, "missing.pdf")},
		"folder instead of file": {dir},
		"file instead of folder": {"receive", file},
	}
	for name, args := range tests {
		var out bytes.Buffer
		if err := run(context.Background(), args, &out, false); err == nil {
			t.Errorf("%s: no error for %q", name, args)
		}
	}
}

func TestRunStopsOnInterrupt(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	file := fixtureFile(t, t.TempDir(), "receive", []byte("ticket"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	result := make(chan error, 1)
	go func() {
		// "--" lets a file share its name with a command.
		result <- run(ctx, []string{"--", file}, writer, false)
		_ = writer.Close()
	}()
	var screen strings.Builder
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		screen.WriteString(scanner.Text() + "\n")
		if strings.HasPrefix(scanner.Text(), "http://") {
			cancel()
			break
		}
	}
	go func() { _, _ = io.Copy(io.Discard, reader) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("result after interrupt: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("toss did not stop after the interrupt")
	}
	if !strings.Contains(screen.String(), "Ready to download: receive") || strings.Contains(screen.String(), "\x1b[") {
		t.Fatalf("screen:\n%s", screen.String())
	}
}

func TestRunReportsFinishedDownload(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	shortGrace(t, 100*time.Millisecond)
	file := fixtureFile(t, t.TempDir(), "ticket.pdf", []byte("ticket"))
	reader, writer := io.Pipe()
	guard := time.AfterFunc(5*time.Second, func() { _ = reader.CloseWithError(errors.New("timed out")) })
	defer guard.Stop()
	result := make(chan error, 1)
	go func() {
		result <- run(context.Background(), []string{file}, writer, false)
		_ = writer.Close()
	}()
	scanner := bufio.NewScanner(reader)
	link := ""
	for link == "" && scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "http://") {
			link = scanner.Text()
		}
	}
	readReply(t, downloadFromPage(t, &http.Client{Timeout: 3 * time.Second}, link))
	var screen strings.Builder
	for scanner.Scan() {
		screen.WriteString(scanner.Text() + "\n")
	}
	if err := <-result; err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(screen.String(), "Done: ticket.pdf") || !strings.Contains(screen.String(), "The link closes in") {
		t.Fatalf("screen:\n%s", screen.String())
	}
}
