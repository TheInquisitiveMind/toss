# toss

[Polski](README.md) · **English**

A simple app that lets you transfer files between your laptop and phone over your home Wi-Fi. Your laptop displays a QR code, and your phone opens the transfer page in its browser.
Finally, no more uploading files to cloud storage or emailing them to yourself! :)

## Getting started

**Requirements:** Go 1.25 or newer.

Get the code and build the program:

```sh
git clone https://github.com/TheInquisitiveMind/toss.git
cd toss
go build .
```

On the first build, Go downloads the project dependencies. On macOS and Linux, run `./toss`. On Windows PowerShell, use `.\toss.exe`.

You can also install the program with a single command, without downloading the code:

```sh
go install github.com/TheInquisitiveMind/toss@latest
```

Go saves the `toss` program in `~/go/bin` (on Windows, `%USERPROFILE%\go\bin`). Add that directory to your PATH to run `toss` from anywhere. In the examples below, type `toss` instead of `./toss`.

## From laptop to phone

```sh
./toss "concert ticket.pdf"
```

Choose an existin file. Connect your phone to the same Wi-Fi network as your laptop, scan the QR code with your camera, and tap **Download file**. Below the QR code, you'll find an address you can copy. If your terminal doesn't display the QR code correctly, open that address on your laptop with `/qr.png` appended. Simply opening the page lets you check the file name and size. The transfer only starts when you tap the button.
<img src="img.png" width="250" height="400">

## From phone to laptop

```sh
./toss receive
```

Scan the QR code, choose a photo or document, and tap **Send to laptop**. The terminal will display the path to the saved file. By default, the file is saved in the directory where you ran the command. You can specify another existing directory, e.g. `./toss receive "$HOME/Downloads"`.

You can send a single file of up to 512 MB from your phone.

## Local MCP assistant

This is a separate mode.

The MCP client launches the program on your laptop via stdio. Add a `toss` server entry to your client's configuration. Replace both paths with the actual absolute paths to the compiled program and an existing directory containing the files you want to share.

```json
{
  "mcpServers": {
    "toss": {
      "command": "/Users/jack/bin/toss",
      "args": ["mcp", "/Users/jack/for-send"]
    }
  }
}
```

On Windows, you can use `"C:\\Tools\\toss.exe"` and `"C:\\Users\\Ola\\Do-wyslania"`. The name of the configuration section depends on the client.

You can then ask your assistant: *"Show me a QR code to download plan.pdf to my phone"*. The `toss_file` tool accepts `{"path":"plan.pdf"}`. The path is relative to the selected directory. The assistant receives a PNG image of the QR code and an address for your phone. If the client only displays text, open the provided QR image link on your laptop. The MCP client should remain running until the transfer is complete. The assistant can have up to three active links at a time. It can create another one once an existing link has been used or has expired.

## Network and transfer time

You have five minutes to start the transfer. After a successful upload from your phone, the program closes the link at once. After a successful download to your phone, the link stays open for 30 more seconds, because some phones, such as iPhone, request the file a second time, and then closes. Once started, a transfer can take up to 30 minutes.

If your phone can't open the page, check that both devices are connected to the same network and that your laptop's firewall allows the app to accept connections on private networks. Guest Wi-Fi networks may isolate devices from one another. If you have multiple network interfaces or an active VPN, set `TOSS_IP` to the IPv4 address of your laptop's Wi-Fi interface. Example for macOS and Linux: `TOSS_IP=192.168.1.15 ./toss ticket.pdf`. In PowerShell, set `$env:TOSS_IP = '192.168.1.15'` before running the program.

If something doesn't work, run the program with `TOSS_DEBUG=1` (in PowerShell, `$env:TOSS_DEBUG = '1'`). The terminal then shows every request from your phone, without the secret part of the address.

## License

This program is released under the MIT License. See [LICENSE](LICENSE) for the full text.
