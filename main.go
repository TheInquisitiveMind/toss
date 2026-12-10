package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

const usage = `toss - move a file between your laptop and phone over Wi-Fi

  toss FILE               show a QR code for downloading FILE
  toss receive [FOLDER]   receive one file, into the current folder by default
  toss mcp [FOLDER]       run a local MCP server for FOLDER
  toss -- FILE            send a file whose name matches a command

Connect both devices to the same Wi-Fi network. The link waits 5 minutes.
To choose a network adapter, set TOSS_IP to its IPv4 address.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, colorOutput(os.Stdout))
	interrupted := ctx.Err() != nil
	cancel()
	switch {
	case err == nil:
	case interrupted && errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "\ntoss: interrupted, sharing stopped.")
		os.Exit(130)
	default:
		fmt.Fprintln(os.Stderr, "toss:", err)
		os.Exit(1)
	}
}

// run executes one command. color enables ANSI colours for the terminal QR code.
func run(ctx context.Context, args []string, out io.Writer, color bool) error {
	if len(args) == 0 {
		_, err := io.WriteString(out, usage)
		return err
	}
	var session *ticket
	var err error
	switch args[0] {
	case "-h", "--help", "help":
		_, err = io.WriteString(out, usage)
		return err
	case "receive", "mcp":
		if len(args) > 2 {
			return errors.New("give one folder")
		}
		dir := "."
		if len(args) == 2 {
			dir = args[1]
		}
		if args[0] == "mcp" {
			return runMCP(ctx, dir)
		}
		session, err = startReceive(ctx, dir, linkTTL)
	default:
		if args[0] == "--" {
			args = args[1:]
		}
		if len(args) != 1 || args[0] == "" {
			return errors.New("give one file, e.g. toss ticket.pdf")
		}
		file, openErr := openRegular(args[0], os.Stat, os.Open)
		if openErr != nil {
			return openErr
		}
		session, err = startSend(ctx, file, linkTTL)
	}
	if err != nil {
		return err
	}
	defer session.stop()
	fmt.Fprintf(out, "%s\nScan the code with your phone on the same Wi-Fi network.\n\n", session.label)
	for _, row := range session.rows {
		if color {
			// Use explicit colours so light and dark terminals show the same QR polarity.
			fmt.Fprintf(out, "\x1b[30;107m%s\x1b[0m\n", row)
		} else {
			fmt.Fprintln(out, row)
		}
	}
	fmt.Fprintf(out, "\n%s\nThe link waits until %s. Press Ctrl+C to stop sharing.\n", session.url, session.expires.Format("15:04:05"))
	var result outcome
	select {
	case name := <-session.sent:
		// The link stays open a little longer in case the phone asks again.
		fmt.Fprintf(out, "Done: %s\nThe link closes in %s. Press Ctrl+C to close it now.\n", name, session.grace)
		return (<-session.done).err
	case result = <-session.done:
	}
	if result.err != nil {
		return result.err
	}
	_, err = fmt.Fprintln(out, "Done:", result.name)
	return err
}

// A character cell holds two square QR modules, one above the other.
func terminalRows(matrix [][]bool) []string {
	rows := make([]string, 0, (len(matrix)+1)/2)
	for y := 0; y < len(matrix); y += 2 {
		line := make([]rune, len(matrix[y]))
		for x, top := range matrix[y] {
			bottom := y+1 < len(matrix) && matrix[y+1][x]
			switch {
			case top && bottom:
				line[x] = '█'
			case top:
				line[x] = '▀'
			case bottom:
				line[x] = '▄'
			default:
				line[x] = ' '
			}
		}
		rows = append(rows, string(line))
	}
	return rows
}

func openRegular(name string, stat func(string) (os.FileInfo, error), open func(string) (*os.File, error)) (*os.File, error) {
	info, err := stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("choose a regular file (%s)", filepath.Base(name))
	}
	return open(name)
}
