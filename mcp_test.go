package main

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectMCP(ctx context.Context, t *testing.T, dir string) *mcp.ClientSession {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	serverSide, clientSide := mcp.NewInMemoryTransports()
	serverSession, err := newMCPServer(ctx, root).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	clientSession, err := client.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func callShare(ctx context.Context, t *testing.T, session *mcp.ClientSession, path string) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "toss_file", Arguments: map[string]any{"path": path}})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// phoneURL returns the address for the phone, the last line of the tool's text.
func phoneURL(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("no link")
	}
	lines := strings.Split(text.Text, "\n")
	return lines[len(lines)-1]
}

func TestMCPToolSharesFileAndReturnsQR(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	dir := t.TempDir()
	fixtureFile(t, dir, "plan.txt", []byte("saturday"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session := connectMCP(ctx, t, dir)
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "toss_file" {
		t.Fatalf("tool list: %v, %v", list, err)
	}
	if !callShare(ctx, t, session, "../plan.txt").IsError {
		t.Fatal("MCP accepted a path outside the folder")
	}
	outside := fixtureFile(t, t.TempDir(), "private.txt", []byte("outside the folder"))
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err == nil && !callShare(ctx, t, session, "link").IsError {
		t.Fatal("MCP shared a file outside the folder through a symlink")
	}
	result := callShare(ctx, t, session, "plan.txt")
	if result.IsError || len(result.Content) != 2 {
		t.Fatalf("response: %+v", result)
	}
	image, ok := result.Content[1].(*mcp.ImageContent)
	if !ok || image.MIMEType != "image/png" {
		t.Fatal("no QR image")
	}
	if _, err := png.Decode(bytes.NewReader(image.Data)); err != nil {
		t.Fatal(err)
	}
	phone := &http.Client{Timeout: 3 * time.Second}
	res := downloadFromPage(t, phone, phoneURL(t, result))
	if got := readReply(t, res); got != "saturday" {
		t.Fatalf("downloaded %q", got)
	}
}

func TestMCPLimitsActiveShares(t *testing.T) {
	t.Setenv("TOSS_IP", "127.0.0.1")
	shortGrace(t, 100*time.Millisecond)
	dir := t.TempDir()
	fixtureFile(t, dir, "plan.txt", []byte("saturday"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session := connectMCP(ctx, t, dir)
	var first string
	for i := range maxActiveShares {
		result := callShare(ctx, t, session, "plan.txt")
		if result.IsError {
			t.Fatalf("share %d: %+v", i+1, result)
		}
		if i == 0 {
			first = phoneURL(t, result)
		}
	}
	if !callShare(ctx, t, session, "plan.txt").IsError {
		t.Fatal("MCP went over the active link limit")
	}
	// A used link frees its slot once its grace period ends.
	readReply(t, downloadFromPage(t, &http.Client{Timeout: 3 * time.Second}, first))
	deadline := time.Now().Add(3 * time.Second)
	for callShare(ctx, t, session, "plan.txt").IsError {
		if time.Now().After(deadline) {
			t.Fatal("a used link did not free its slot")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
