# emsg

## Installation and Execution

An emergency, quick-setup, no requirements messenger to use when you cannot access the internet.
First setup a folder on the server and upload the server binary, along with
the `static` and `templates` folder(All available in the release bundle).
To run it, you just need to upload the binary to the server and run:

```bash
PORT=4000 ./emsgkas
```

Then open `http://<server address>:4000` in a browser. Everything the pages need
is in the bundle; neither the server nor the browsers need the internet.

### Settings

All of them are optional environment variables.

| Variable | Default | |
|---|---|---|
| `PORT` | `4000` | |
| `TLS_ENABLED` | | `true` serves https instead of http |
| `TLS_STRATEGY` | | `generate` makes a self-signed certificate for the IP in `TLS_DOMAIN`; `load` reads `cert.pem` and `key.pem` |
| `SESSION_SECRET` | random | At least 32 characters. Set it to keep people logged in when the server restarts |
| `MAX_CONNECTIONS` | `500` | Open chats in total. `0` is no limit, here and below |
| `MAX_CONNECTIONS_PER_USER` | `5` | |
| `MAX_CONNECTIONS_PER_IP` | `100` | Use `0` behind a proxy, where everyone has the proxy's address |
| `BASE_PATH` | `/` | The path prefix, such as `/emsg`, if a proxy serves the app under one and strips it |

### Encryption

The key button in a chat sets a key. Everyone who should read the messages must
enter the same key. It works over plain http too, but there anyone who controls
the network can change the page itself. Use https if you can. Plain http also
has no desktop notifications, because browsers don't allow them there.

There are no passwords: anyone who knows a room's name can join it.

## Running as a Service

you can use the `emsgkas.service` as an example to setup a systemd service. To do so, follow the steps below

1. Copy `emsgkas.service` to `/etc/systemd/system`
2. Edit the WorkingDirectory, Executable, and PORT(optional)
3. Run the following commands to enable and start the service

```bash
sudo systemctl enable emsgkas
sudo systemctl start emsgkas
```

## Running locally
Before running the application in a local environment, make sure to first
build the AES256 encryption wasm module with the following commands:

```bash
make encryption-wasm   # builds static/kasenc.wasm and copies Go's loader
go run .
make test
make package           # release bundles for every platform, in dist/
```

## TODO

- [x] Scroll to bottom
- [x] HTTPS
- [x] WS ping pong
- [x] AES256 Encryption
- [ ] Local storage message history and message ids
- [ ] file upload
- [ ] Emojis
