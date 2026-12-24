![Faro — Watch Together](branding/banner/faro-github-banner-1500x500.png)

# Faro

Faro keeps video playback in sync for people watching together. Host a room,
send an invite, and use the media player you already have.

**[Download the latest release](https://github.com/Pouya-Amiri/Faro/releases/latest)**
for Windows, macOS or Linux.

## Features

- **Synchronized playback:** play, pause, seeking and position stay together.
- **Shared queue:** local files, HTTP(S) streams and YouTube links, with
  shuffle and a wheel to pick what's next.
- **File sharing:** friends who don't have a file can stream it from someone
  who does.
- **Precaching:** save a queued YouTube link or a friend's file ahead of time.
- **Rooms:** chat, moderation and automatic reconnection.
- **No setup to host:** no account and no port forwarding.

## Get started

1. Install a [supported player](#supported-players) and [Faro](#install).
2. Choose **Host room**, leave hosting on **Easy · peer to peer**, and start
   the room.
3. Send the invite to your friends. They paste it into **Join room**, or open
   the `faro://` link if Faro is installed.
4. Add files or links to the queue and press play.

Keep Faro open while you host. Treat invites as private: anyone with a valid
one can enter the room.

## Supported players

| Player | Windows | macOS | Linux |
| --- | :---: | :---: | :---: |
| [mpv](https://mpv.io/) (recommended) | ✓ | ✓ | ✓ |
| [VLC](https://www.videolan.org/vlc/) | ✓ | ✓ | ✓ |
| [Memento](https://github.com/ripose-jp/Memento) | ✓ | ✓ | ✓ |
| [mpv.net](https://github.com/mpvnet-player/mpv.net) | ✓ | | |
| [IINA](https://iina.io/) | | ✓ | |
| [Faro Player](https://github.com/Pouya-Amiri/Faro-Player) (TBD) | ✓ | | ✓ |

Faro finds standard installations by itself; you can set a custom path and
launch arguments on the connection screen. Flatpak players are not supported,
because their sandbox hides the control endpoint Faro needs.

## Install

| Platform | Desktop app |
| --- | --- |
| Windows x86-64 | Installer or portable ZIP |
| macOS 12 or later, Apple Silicon or Intel | DMG |
| Linux x86-64 | DEB, RPM or AppImage |

**Windows and macOS** may warn about an unknown developer, because the builds
are not signed with a paid developer certificate. [Verify the
download](#verify-a-download), then choose **More info → Run anyway** on
Windows, or **Open Anyway** under **Privacy & Security** on macOS.

**The AppImage** must be made executable with `chmod +x Faro-*.AppImage`, and
uses your system's GTK 4 and WebKitGTK 6:

- Fedora: `gtk4` and `webkitgtk6.0`
- Ubuntu/Debian: `libgtk-4-1` and `libwebkitgtk-6.0-4`

The DEB and RPM install these for you.

### Verify a download

Compare the file with `SHA256SUMS.txt` from the same release, or check its
build provenance with the GitHub CLI:

```sh
gh attestation verify <file> -R Pouya-Amiri/Faro
```

## YouTube

YouTube links need [`yt-dlp`](https://github.com/yt-dlp/yt-dlp) and a
JavaScript runtime, preferably [Deno](https://deno.com/) 2.3 or later. Faro
detects both; restart it after installing them.

If YouTube asks to confirm you're not a bot, choose a browser you're signed in
with under **Preferences → YouTube**. yt-dlp reads that browser's YouTube
cookies on your computer and sends them only to YouTube. YouTube can flag
accounts used with tools like yt-dlp, so a spare account is the safer choice.

## Sharing and precaching

If you have your own copy of a queued file, Faro can play that one. Otherwise,
when the queue plays a file someone is missing, a participant who has it
streams it to them. To share only by hand, turn off **Share files
automatically** in Preferences and use **Share file** instead.

To avoid buffering, right-click a YouTube link or a friend's shared file in
the queue and choose **Precache**. Copies are kept for two weeks, or until you
choose **Remove precached copy**.

Sharing needs a direct connection between the two computers. On networks that
don't allow one, the room still works through an encrypted relay, but each
person needs their own copy of the file.

## Privacy and security

- Connections use TLS 1.3, and invites pin the host's exact certificate. There
  is no plaintext or click-through fallback.
- Easy hosting connects through
  [Tailcat](https://github.com/tailscale/tailcat), without a Tailscale account.
  Its relay cannot read room traffic.
- Local paths never reach the room server. Files are matched by fingerprints
  of their content.
- Only individual files are shared, never a folder or your media library.

## Run your own server

To host on a reachable machine, choose **Advanced · server address and port**
in the app, or run the standalone `faro-server` from the
[releases page](https://github.com/Pouya-Amiri/Faro/releases/latest):

```sh
export FARO_JOIN_TOKEN="$(openssl rand -hex 32)"
faro-server --invite-host watch.example.com --print-invite
```

This listens on TCP port 8999 and prints an invite. Keep the same token across
restarts so the invite stays valid; without a token, the server is open to
anyone who can reach it. Run `faro-server --help` for all options.

## Build from source

You need Go 1.27, [Wails v3](https://wails.io/) and the WebView development
libraries for your platform (GTK 4 and WebKitGTK 6 on Linux).

```sh
wails3 build           # build the app
wails3 package         # create a platform-native package
go test -race ./...    # run the tests
```

## License

Faro is released under the [Mozilla Public License 2.0](LICENSE). Bundled
components keep the licenses listed in
[Third-Party Notices](THIRD_PARTY_NOTICES.txt).
