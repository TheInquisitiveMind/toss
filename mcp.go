package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxActiveShares limits how many links the assistant can keep open at once.
const maxActiveShares = 3

type shareArgs struct {
	Path string `json:"path" jsonschema:"Path to the file, relative to the folder the user shared"`
}

func runMCP(ctx context.Context, folder string) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	server := newMCPServer(life, root)
	return server.Run(life, &mcp.StdioTransport{})
}

func newMCPServer(life context.Context, root *os.Root) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "toss", Version: "1.0.0"}, nil)
	tool := &mcp.Tool{
		Name:        "toss_file",
		Description: "Shares the given file with a phone on the local network. Returns a QR code as a PNG image and a one-time link. Show the QR code to the user.",
	}
	slots := make(chan struct{}, maxActiveShares)
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, args shareArgs) (*mcp.CallToolResult, any, error) {
		if !filepath.IsLocal(args.Path) {
			return nil, nil, errors.New("give a relative path inside the shared folder")
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		select {
		case slots <- struct{}{}:
		default:
			return nil, nil, errors.New("too many active links. Wait until one is used or expires")
		}
		f, err := openRegular(args.Path, root.Stat, root.Open)
		if err != nil {
			<-slots
			return nil, nil, fmt.Errorf("cannot open file %q", args.Path)
		}
		// The HTTP transfer outlives this tool call, up to the process lifetime.
		t, err := startSend(life, f, linkTTL)
		if err != nil {
			<-slots
			return nil, nil, err
		}
		go func() {
			<-t.done
			<-slots
		}()
		if err := ctx.Err(); err != nil {
			t.stop()
			return nil, nil, err
		}
		description := fmt.Sprintf("%s\nScan the QR code with a phone on the same Wi-Fi network. The link waits until %s.\nQR code to open on the laptop: %s/qr.png\nAddress for the phone:\n%s", t.label, t.expires.Format("15:04:05"), t.url, t.url)
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: description},
			&mcp.ImageContent{Data: t.qrPNG, MIMEType: "image/png"},
		}}, nil, nil
	})
	return server
}
