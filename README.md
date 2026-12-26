# applemusic-tui — Apple Music in your terminal, on macOS, Linux and Windows

**English** · [Русский](README.ru.md)

![Go 1.26](https://img.shields.io/badge/Go-1.26-555?style=flat-square&logo=go&logoColor=white)
![Platforms](https://img.shields.io/badge/platforms-macOS%20%C2%B7%20Linux%20%C2%B7%20Windows-555?style=flat-square)
![License: MIT](https://img.shields.io/badge/license-MIT-555?style=flat-square)

`amtui` is a terminal Apple Music player — a full TUI client with catalog
search, a live audio spectrum visualizer and synced lyrics, running on **Linux
as well as macOS**. It drives the official Apple Music web player inside a
hidden Chromium, so playback is the real thing. No DRM hacks: the browser plays
the audio legally, amtui just gives it a terminal face.

<p align="center"><img src="docs/media/demo.gif" alt="amtui — Apple Music in the terminal" width="800"></p>

## Why amtui

Terminal Apple Music clients are usually AppleScript remotes for the macOS
Music.app: Mac-only, and limited to steering an app that has to be running
anyway. amtui talks to Apple Music's **web** player through MusicKit instead,
which changes what is possible:

- **Linux, not just macOS.** The same Go binary runs on both. (Linux support is
  newer — see the note under [Requirements](#requirements).)
- **The full catalog, in the terminal.** Search songs, albums, artists and playlists
  straight from MusicKit — no desktop app in the loop.
- **A real spectrum visualizer.** Actual system-audio PCM through an FFT, not a
  decorative animation.
- **Synced lyrics** from LRCLIB, with the album cover rendered next to them.
- **Your credentials stay out of the terminal.** You sign in inside a real
  browser window, so 2FA and captcha just work.

## Features

- **Full Apple Music catalog** — search songs, albums, artists and playlists, plus your
  recently played, straight from MusicKit.
- **Queue** — jump to any track, append to queue, play next.
- **Recently played** — a cover grid under the queue: your last ten albums,
  playlists and singles as half-block artwork, arrow keys to pick, `↵` to play.
- **Live visualizer** — what is actually playing: system-audio PCM through a
  4096-sample Hann-window FFT into 32 bands (denser at low frequencies), 30 fps.
  CoreAudio process tap on macOS, PipeWire/PulseAudio monitor on Linux. Falls
  back to a clearly labeled simulated animation when live capture is
  unavailable. Three looks, cycled with `v`: Winamp-style **bars**, a spinning
  **torus** whose tube corrugates with the spectrum, and a wireframe **sphere**
  that turns slowly and pumps with the bass.
- **Synced lyrics** — timestamped lines from [LRCLIB](https://lrclib.net),
  no API keys, with the album cover rendered beside them in half-block color.
- **Last.fm scrobbling** — optional, off until you set it up. Counts time
  actually listened, so seeking to the end does not scrobble a track.
- **MPRIS on Linux** — media keys, panel widgets, lock screens and `playerctl`
  drive it like any desktop player. Appears automatically when there is a
  session bus.
- **Themes** — six built-in palettes cycled with `t`, overridable per color in
  a config file, plus an `auto` mode that pulls the accent from the artwork.
- **Transport** — play/pause, next/prev, seek, volume, shuffle, repeat, and a
  progress bar drawn as the waveform of what you have already heard.
- **10-band equalizer** — real Web Audio filters on the playback chain, `Q` to
  swap the visualizer for it, presets cycled with `P`, gains persisted across
  runs.
- **Safe sign-in** — you log in inside a real browser window; your Apple ID
  credentials never touch the terminal.

## How it works

Apple Music has no public streaming API, and grabbing the stream would mean
breaking DRM — off the table. Instead, the browser plays the music legally and
amtui remote-controls it:

```
┌──────────────┐   chromedp (CDP)   ┌───────────────────────────┐
│  amtui (Go)  │ ◄────────────────► │ hidden Chromium           │
│  Bubble Tea  │                    │ music.apple.com, signed in│
└──────────────┘                    │ window.MusicKit (JS API)  │
                                    └───────────────────────────┘
```

One Go binary. It spawns a hidden Chromium with a persistent profile in
`~/.config/amtui/chrome` and talks to `window.MusicKit` in page context —
search, queue, play/pause, seek, now playing. No DOM scraping. Audio goes out
through the system mixer (the web player serves AAC 256; no lossless).

<a id="requirements"></a>

## Requirements

- An active **Apple Music subscription**
- **Go 1.26+** (to build from source)
- **Chrome or Chromium**
  - macOS: any recent Chrome/Chromium
  - Linux: a Widevine-capable browser — `google-chrome`, or Chromium with the
    Widevine plugin (e.g. `chromium-widevine` on the AUR)
  - Windows: Google Chrome or Microsoft Edge (auto-detected; `AMTUI_CHROME`
    overrides)
- **macOS 14.2+** (the live visualizer uses a CoreAudio process tap),
  or **Linux** with `pipewire-pulse` (or plain PulseAudio) for live capture

> Linux support is **experimental** — designed for Arch/Ubuntu, currently less
> tested than macOS. On Hyprland the browser window is auto-hidden into a
> special workspace (Wayland forbids offscreen positioning); other Wayland
> compositors may leave the window visible for now.

> On Windows the visualizer uses WASAPI loopback on the default output
> with a float32 mix. When capture is unavailable it switches to SIMULATED.
> Use Windows Terminal or run `winpty amtui` from Git Bash.

## Install

### Prebuilt binaries

Grab the archive for your platform from the
[latest release](https://github.com/k1y0miiii/applemusic-tui/releases/latest) —
macOS (Apple Silicon / Intel), Linux (x86-64 / arm64) and Windows
(x86-64 / arm64):

```sh
tar -xzf amtui-*-linux-amd64.tar.gz
sudo install -m755 amtui-*/amtui /usr/local/bin/amtui
amtui --version
```

Every release ships a `SHA256SUMS` file; verify with `shasum -a 256 -c SHA256SUMS`.

macOS binaries are unsigned, so the first launch needs
`xattr -d com.apple.quarantine amtui` (or right-click → Open).

Windows: unzip the archive and run `amtui.exe` from Windows Terminal or
PowerShell. The binary is unsigned, so SmartScreen may say "Windows protected
your PC" — click More info → Run anyway. If Defender quarantines it (a known
false positive for stripped Go binaries), build from source with `install.ps1`
instead.

### From source

```sh
git clone https://github.com/k1y0miiii/applemusic-tui
cd applemusic-tui
./install.sh
```

The script builds from source and installs `amtui` (plus `applemusic` and
`applemusic-tui` aliases) into `~/.local/bin`, adding it to PATH for
zsh / bash / fish. `--prefix DIR` installs elsewhere, `--no-path` leaves your
shell config alone. If Chrome is missing, the installer offers to install it
(Homebrew on macOS, the official `.deb` or AUR on Linux).

On macOS the live visualizer needs the Xcode Command Line Tools
(`xcode-select --install`) — the installer checks for them.

Prefer doing it by hand? `go build -o amtui .` works too; a `CGO_ENABLED=0`
build runs the visualizer in simulated mode instead of capturing real audio.

Run the test suite with `make test`, or `make verify` for the full check.

#### Windows

```powershell
git clone https://github.com/k1y0miiii/applemusic-tui
cd applemusic-tui
powershell -ExecutionPolicy Bypass -File .\install.ps1
```

The script builds `amtui` from source and installs it (plus `applemusic` and
`applemusic-tui` shims) into `%LOCALAPPDATA%\Programs\amtui`, adding that
directory to your user PATH. `-Prefix DIR` installs elsewhere, `-NoPath`
leaves your PATH alone. Needs Go 1.26+ and Git on PATH; no admin rights
required.

> Building all release archives yourself: `make dist`. macOS is the only host
> that produces a complete set — the darwin builds need cgo for the CoreAudio
> visualizer, while the Linux and Windows targets are pure Go and
> cross-compile from anywhere.

## First run

1. Launch `./amtui` — a **visible** browser window opens on music.apple.com.
2. Sign in with your Apple ID. It is a normal browser, so 2FA and captcha
   just work.
3. Done — the window hides and the TUI takes over. The session persists in
   `~/.config/amtui/chrome`, so next launches go straight to the player.


## Keys

### Player

| Key | Action |
| --- | --- |
| `Space` | Play / pause |
| `n` / `p` | Next / previous track |
| `Tab` | Cycle focus: queue → recently played → transport |
| `j` `k` / `↓` `↑` | Queue: move selection · Recent: move a grid row · Transport: volume down / up |
| `Enter` | Play the selected queue track or recently-played cover |
| `←` / `→` | Recent: previous / next cover · Transport: seek −5 s / +5 s |
| `s` | Toggle shuffle |
| `r` | Cycle repeat mode |
| `?` | Show every key |
| `v` | Cycle visualizer: bars → torus → sphere |
| `t` | Cycle color theme |
| `B` | Show or hide the player’s Chrome window to check for Apple Music prompts |
| `R` | Reload the web player if it wedges |
| `/` | Open search |
| `q` / `Ctrl+C` | Quit |
| `d` / `J` / `K` | Remove / move down / move up in queue. Current track is protected |
| `M` / `L` | Mini player / karaoke. Mini is automatic below 70×22 |
| `[` / `]` | Shift lyrics by 250 ms. Click a synced line to seek |
| `S` | Sleep timer for 15, 30, 60 minutes or off |
| `H` / `U` | Local statistics / restore and play saved queue |
| `?`, then `Tab` | Second help page |

A 🚫 marks songs restricted in the web player. The queue skips them and
excludes them from the remaining time. MusicKit may remove restricted songs
before the queue reaches amtui. You can still see their markers in search
and album or playlist details. An Explicit label alone does not block a song.

By default, amtui keeps Apple Music’s content filter and autoplay settings
at startup and after **R**. This is equivalent to `AMTUI_WEB_SETTINGS=1`.
Press **a** to see `Web settings` and the profile and queue filters.
Even with `profile on`, amtui relies on MusicKit’s decision for each song.
Press **Esc** to close the panel. If only the queue filter is on, select
the album or playlist again to rebuild the queue.

If playback stays at 0:00, press **B** in the main view. The player uses
a separate browser profile, so Apple Music may need your input even when
the track plays in your usual browser. For `mk-007 CONTENT_RESTRICTED`,
check your account and content restrictions in that window. Try playing
the same song there and check for a prompt. Then return to the
terminal and press **B** to hide the window. Press **Space** to resume a
paused track. **R** reloads the player and clears remembered restrictions
after a settings change. Reloading replaces the queue.

To turn off parental controls, open **B**, go to account settings →
Parental Controls → Content Restrictions and select Off. Confirm with
your passcode if prompted. If **a** still shows `profile on` after a
reload, test the track in that same browser window. MusicKit reports
the active web filter separately from settings on other devices.

With `mk-160 CONTENT_UNAVAILABLE`, MusicKit could not load audio. This
error alone does not establish a parental control restriction. A ⚠ in the
queue marks an item that MusicKit reports as unavailable. Select the song
again from search to retry it.

Open **a** to check `Explicit on web account`. Each time the panel opens,
amtui asks Apple whether the account restricts explicit music on the web.
`restricted` means Apple reports a restriction. `no restriction listed`
means the response lists no music restriction. Missing or unrecognized
data shows as `unknown`. This status alone never blocks a playback attempt.

If Apple still reports a restriction with parental controls off, open
**Shift+B** → Parental Controls, turn on Content Restrictions and select
Music and Podcasts → Explicit if permitted for your account. Reopen **a**
and select the song again from search. Turning the switch off may reset
the web player to Clean.

To restore the previous behavior, run `AMTUI_WEB_SETTINGS=0 amtui`.
At startup and after **R**, amtui asks MusicKit to turn off the explicit
filter. It also enables autoplay once playback starts. MusicKit may save
these changes in the browser profile. Returning to the default mode leaves
saved settings in place.

### Mouse

Click a queue row or a cover to play it, click the progress bar to seek, and
scroll the wheel over the queue or the cover grid to move the selection.

### Search

| Key | Action |
| --- | --- |
| typing | Edit the query |
| `Enter` | In input: search (empty query — your library) · Play a song or open an artist, album or playlist |
| `Tab` | Next tab: RECENT / SONGS / ALBUMS / PLAYLISTS / ARTISTS |
| `↓` `↑` / `j` `k` | Move through results (`↓` from the input dives into the list) |
| `a` / `A` | Add to the end of the queue / play next |
| `p` | Play selection or the entire open album / playlist |
| `f` / `l` | Add to Apple Music favorites / library |
| `PgUp` / `PgDn`, wheel | Scroll results. More load near the end of the list |
| `Esc` | Back or close search |

<p align="center"><img src="docs/media/search.png" alt="Search overlay" width="800"></p>
<p align="center"><img src="docs/media/lyrics.png" alt="Queue, live visualizer and synced lyrics" width="800"></p>

## Control from another terminal

Start the usual player or run `amtui daemon` in the foreground without
the TUI, for example in tmux. Sign-in requires a graphical desktop.
Run these commands as the same user in a second terminal.

```sh
amtui search "Massive Attack"
amtui play
amtui now-playing --json
amtui lyrics
amtui next
amtui prev
amtui sleep 20m
amtui sleep status
amtui sleep off
amtui pause
amtui stop
```

For a specific item use `amtui play song ID`, also available with `album`
and `playlist`. The `stop` command exits the player. Commands use an
authenticated loopback TCP endpoint. For optional Discord Rich Presence set
`AMTUI_DISCORD_CLIENT_ID` to your Discord application ID before launch.
The player shares the title, artist and timing with the local Discord client.

## Local data

See [example configuration](docs/config.example.toml) for custom `[keys]`.
To use TUI history set `enabled = true` under `[history]`. The local SQLite
file `history.db` stores titles, artists, albums, start times and time heard.
It is shared across Apple IDs using the same config directory and persists
after sign-out. Set `save_queue = true` under `[playback]` to save song IDs
and position to `queue.json` on TUI exit. Sign-out clears the saved queue.
Restoring requires tracks available in Apple Music. Both options default to
off. Fetched lyrics are cached under `amtui/lyrics` in the user cache directory.

## Visualizer

Press `v` to cycle three shapes; the choice is remembered in
`~/.config/amtui/vizmode`.

| Mode | What it draws |
| --- | --- |
| `bars` | 32-band spectrum with peak-hold markers. The default. |
| `torus` | A spinning donut. Its tube thickness at each angle comes from the band that owns that slice of the ring, so the shape corrugates with the spectrum. |
| `sphere` | A wireframe globe of latitude rings and meridians, shaded by depth. Frequency maps to latitude symmetrically, so the bass swells its waist. |

The two 3D shapes answer the beat differently. The torus answers with motion: a
bass kick speeds its spin up. The sphere answers with size — it turns at about a
third of that pace and instead swells and contracts on the beat, so the pump is
what you watch rather than the rotation.

Both read the beat as how far the low end rises above its own running average,
not as how loud it is. The bands are normalized over a 63 dB window, so a kick
riding 6 dB above the sustained bass moves the absolute number by a tenth and
across a track the low end sits high and nearly flat — driving anything from it
leaves the shape sitting still.

The bars do neither; they are the spectrum itself. Independent of the mode, the
panel borders pulse with the bass — `visualizer.pulse` turns that off.

Both 3D shapes are plain ASCII over the same 32 bands the bars use, so they cost
no extra audio work and follow the active theme's accent colors.

## MPRIS (Linux)

amtui publishes itself on D-Bus as `org.mpris.MediaPlayer2.amtui`, so the
desktop can drive it without the terminal being focused:

```sh
playerctl -p amtui play-pause
playerctl -p amtui metadata
```

Media keys, panel applets and lock screens pick it up on their own. Play,
pause, next, previous, seek and volume are wired; there is no track list and
nothing to raise, and both are declared as such. It appears whenever a session
bus is present and is silently skipped when there is not — a TTY, a container,
or macOS.

## Last.fm

Scrobbling is opt-in. Create an API account at
[last.fm/api/account/create](https://www.last.fm/api/account/create), put the
key and secret under `[lastfm]` in `~/.config/amtui/config.toml`, then run:

```sh
amtui lastfm-auth
```

It prints a link to approve, and saves the session key to
`~/.config/amtui/lastfm` (mode 600) — the key never has to go in the config
file. Nothing is sent until all three parts are present.

Tracks scrobble after half their length or four minutes, whichever comes first,
and never below 30 seconds — Last.fm's own rules. The clock counts time actually
listened rather than the playback position, so dragging the progress bar to the
end does not count as a play.

## Themes

Six built-in themes: `apple` (default), `catppuccin`, `gruvbox`, `nord`, `mono`
and `auto`. Press `t` to cycle them; the choice is remembered in
`~/.config/amtui/theme`.

`auto` takes its accent from the dominant color of the current track's album
art. Only the accent changes — background and text stay neutral, so no cover can
make the interface unreadable.

To pick a theme up front or override individual colors, copy
[`docs/config.example.toml`](docs/config.example.toml) to
`~/.config/amtui/config.toml`. The same file switches the peak markers, the bass
pulse, the waveform progress bar and the album art on or off.

## Configuration

| Environment variable | Effect |
| --- | --- |
| `AMTUI_CHROME` | Path to the Chrome/Chromium binary (overrides auto-detection; also covers Microsoft Edge on Windows) |
| `AMTUI_CONFIG_DIR` | Config directory (default `~/.config/amtui`) |
| `AMTUI_DEBUG` | Run the browser visibly, with verbose logging |

## License

[MIT](LICENSE)
