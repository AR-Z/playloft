# Playloft

Keep your movies, shows, music and home videos on a Windows or Linux computer, or a VPS, and play them on your phone and laptop. Files stay where they are. Devices can play while the host is running.

## Host on Windows

1. Keep `Playloft.exe` and `ffmpeg.exe` together (in `release/playloft-windows/`) and run `Playloft.exe`. Windows may warn that the app is unsigned: choose **More info**, then **Run anyway**.
2. When the firewall asks, allow access on **private networks**. Without this, other devices can't connect.
3. Choose **Add a Folder**.

Closing the window keeps Playloft hosting. Its icon near the clock opens it again or stops it. **Settings > Start with This Computer** begins hosting when you sign in.

## Host on Linux

    tar xzf playloft-linux-amd64.tar.gz
    cd playloft-linux-amd64
    sh install.sh

Use the `arm64` package on a Raspberry Pi or an ARM server. Install `ffmpeg` from your distribution too, so that every format plays.

## Host on a VPS

    sudo sh install.sh --server
    sudo journalctl -u playloft -n 20 --no-pager

The log shows a one-time setup link that works for an hour. To get a new one, run `sudo systemctl restart playloft`. Set a host password in Settings, so you can always get back in.

**Put HTTPS in front before using it over the internet.** Plain http sends your password and media unencrypted. With [Caddy](https://caddyserver.com) and a domain that points at the server, this is the whole `Caddyfile`:

    media.example.com {
        reverse_proxy localhost:8787
    }

Then block port 8787 in the server's firewall, and enter `https://media.example.com` as the Public Address in Settings.

The service runs as the user `playloft`, which must be able to read your media folders. It may not write to them. To add files from your phone, make the folder writable for that user, run `sudo systemctl edit playloft`, and add:

    [Service]
    ReadWritePaths=/srv/media

## Watch on a phone or laptop

- **Phone, no install:** choose **Add a Device** on the host and point the phone's camera at the code. To keep it as an app, use **Share > Add to Home Screen**. An iPhone may ask you to pair once more there, using a new code.
- **Laptop:** open the address shown in Add a Device. If Playloft is installed there too, Settings lists other hosts on the network.
- **iPhone app:** see below. It can also save movies and songs to play without a connection.
- **TV:** choose the TV button in the player. Playloft finds Chromecast and DLNA televisions on the host's network. On an iPhone, use AirPlay.

Paired devices can play, and keep playlists and favorites. Signing in with the host password also allows changing settings.

## How files are recognized

| Kind | Examples |
| --- | --- |
| Movies | `Charade (1963).mp4`, `The.General.1926.1080p.mkv`, or anything in a folder named Movies |
| Shows | `The Lucy Show S01E02.mkv`, `The Lucy Show/Season 1/S01E02.mkv` |
| Music | The artist, album and track number stored in the file, or else `Artist - Title.mp3` |
| Home videos | Every other video, by folder |

When you add something, Playloft looks up its poster, description, episode names, album cover and lyrics. It asks Wikipedia, TVmaze, MusicBrainz, the Cover Art Archive and LRCLIB, and sends them only titles and artist names. If it picks the wrong one, use **••• > Fix Details**. To keep it offline, turn off **Settings > Look Up Details Online**.

Playloft fetches information, not the movies or music themselves.

## Profiles

Everyone gets their own playlists, favorites and place in each film. Tap your picture at the top and choose **Edit My Profile**, or go to **Settings > Your Profile**, to change your name, photo or color. People can edit only the profile their device uses; the owner can edit them all. Photos stay on the host.

## Plugins

Playloft works with Stremio add-ons. In **Settings > Plugins**, add Cinemeta (movies and shows) or OpenSubtitles with one click, or choose **Add a Plugin** and paste any add-on's link. Links that begin with `stremio://` work too. If an add-on has to be set up first, do that on its own page and paste the link that it gives you.

- Catalogs appear under **Discover** and in Search. Open a title, press **Play** and choose a stream.
- Direct links and HLS streams play in Playloft. YouTube and web links open in the browser.
- **Torrent streams don't play.** Playloft leaves them out and says how many there were. Add-ons that only offer torrents need a service that turns them into direct links.
- Everything goes through the host, so phones never contact an add-on. Only the owner can add or remove plugins, and nobody else sees their links, which can hold private keys.
- Plugins are made by other people. One you add learns which titles you open and the host's internet address. Add only those you trust, and watch only what you may.
## Formats

A file that the device can play is sent as it is. Anything else, such as MKV, AVI or WMA, is converted by the host while you watch, which takes a fairly recent processor for 1080p. On a slow connection the picture steps down by itself, or choose a quality in the player.

Lyrics come from the track, an `.lrc` file with the same name, or LRCLIB. Subtitles come from the video, or an `.srt` or `.vtt` file with the same name.

## Get the IPA

Apple's tools for building iPhone apps only run on a Mac, so GitHub's Macs do it:

1. Put this folder in a GitHub repository.
2. Open the repository's **Actions** tab, then the latest **Build** run.
3. Download **playloft-ipa** once it finishes.

The IPA is unsigned, and an iPhone only accepts signed apps. Sideloadly or AltStore can sign and install it with your Apple Account. With a free account, the app stops opening after 7 days until you sign it again. A paid Apple Developer membership extends that to a year.

On a Mac with Xcode: `brew install xcodegen`, then run `xcodegen generate` in `ios/` and open `Playloft.xcodeproj`.

## Build it yourself

With Node 22+ and Go 1.27+:

    node scripts/build.mjs

| Folder | What it is |
| --- | --- |
| `host/` | The Windows and Linux app, in Go. Tests: `go test ./...` after a build, with ffmpeg installed for the conversion tests |
| `web/` | The interface, in React. The host contains the built copy |
| `ios/` | The iPhone and iPad app, in Swift |
| `tools/` | Fetches FFmpeg for the Windows package |

Options: `-port`, `-data`, `-folder` (repeatable), `-headless`, `-no-open`. `PLAYLOFT_PASSWORD` sets the host password, `PLAYLOFT_FFMPEG` the converter to use.

The Windows package includes [FFmpeg](https://ffmpeg.org), under the GPL (see `ffmpeg-license.txt`), as built by [ffmpeg-static](https://github.com/eugeneware/ffmpeg-static), which links to its source code.
