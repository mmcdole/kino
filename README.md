# Kino

![Kino browsing movies, filtering for Blade Runner, and finding Shōgun with global search](demo.gif?v=4)

> A fast terminal client for browsing and playing media from [Kivo](https://github.com/kivodev/kivo), Plex and Jellyfin servers

## Features

-  Fuzzy search across your entire library
-  Keyboard-first interface with Vim-style navigation
-  Playlist management
-  Watch status tracking and smart resume
-  Inspector panel for detailed metadata
-  Fast, cached browsing with progressive loading
-  Launcher mode for vicinae, fuzzel, rofi, wofi and dmenu

## Quick Start

### Installation

**Download** from [Releases](https://github.com/mmcdole/kino/releases) or install with Go:

```bash
go install github.com/mmcdole/kino/cmd/kino@latest
```

### First Run

Launch Kino and follow the interactive setup:

```bash
kino
```

You'll be prompted to enter your server URL. Kino automatically detects whether it's a [Kivo](https://github.com/kivodev/kivo), Plex or Jellyfin server and guides you through the appropriate authentication. Kivo signs in by code: approve it at the link kino prints, or in any signed-in Kivo app.

Update Kino and Kivo together for the [Kivo API changes](docs/kivo.md) in Kivo `e58ddb36`.

With Kivo, kino reports where you are as you watch, so your resume point follows you to Kivo's other apps. That needs mpv (or IINA or Celluloid, which are built on it); other players play, but leave the resume point where it was. Kivo's audiobooks and videos libraries aren't shown yet.

## Usage

### Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `↑` `↓` `j` `k` | Navigate up/down |
| `←` `→` `h` `l` | Navigate left/right (columns) |
| `Backspace` | Back |
| `Enter` | Play / drill in |
| `p` | Play from start |
| `w` / `u` | Mark watched / unwatched |
| `Space` | Manage playlists |
| `x` | Delete playlist / remove item (in playlists) |
| `f` | Global search |
| `/` | Local filter (current column) |
| `s` | Sort options |
| `i` | Toggle inspector panel |
| `b` | Toggle column borders (off by default) |
| `r` | Refresh current view |
| `R` | Refresh all libraries |
| `g` / `G` | Jump to top / bottom |
| `PgUp` / `PgDn` | Page up/down |
| `Ctrl+u` / `Ctrl+d` | Half page up/down |
| `?` | Show help |
| `L` | Logout |
| `q` / `Ctrl+c` | Quit |

Press `?` to see actions for the current selection. The footer shows up to two of them.
Both `/` and `f` highlight matching characters. Latin accents are optional, so `shogun` finds `Shōgun`.
While filtering, press Enter to keep
the results and browse them. Esc clears the filter.

### Launcher Mode

`kino pick` lists your movies and shows in a dmenu-style launcher (vicinae,
fuzzel, rofi, wofi or dmenu) and plays the one you choose. Movies resume from
the saved position. Shows open an episode list with the next unwatched episode
first. `kino pick --url` prints the stream URL without launching a player.
Kino does not track progress for URLs opened this way.

See [docs/launcher.md](docs/launcher.md) for setup.

## Configuration

Config file: `~/.config/kino/config.yaml` (created on first run).

Kino auto-detects video players (mpv, VLC, IINA, Celluloid, etc.) with resume support. See `config.example.yaml` for custom player setup and all options.

On WSL and Windows, Kino detects Windows-side players (PotPlayer, mpv.exe, VLC) from `PATH` and standard `Program Files` locations, so normal GUI installations work without extra configuration. Custom install locations can be configured via `player.command` in `config.yaml`.

If no media player is found, Kino returns an error prompting you to install mpv (or VLC) or set `player.command`.

### Appearance

Kino uses [theme.example.yaml](theme.example.yaml) as its built-in theme. To customize it, create `theme.yaml` beside your active `config.yaml` (usually `~/.config/kino/theme.yaml`) and restart Kino. Include only the settings you want to change.

![Kino’s default colors, labeled with their theme keys and hex values](docs/theme.svg)

For example, to start with borders and use a blue accent, add these settings to `theme.yaml`.

```yaml
borders: true
colors:
  accent: "#80BFFF"
```

Kino starts borderless by default. Press `b` to toggle column borders for this session. The browser uses your terminal background. Quote `#RRGGBB` colors so YAML preserves them.

Each marker must be one printable character that fits in one terminal cell. The default `▶` marks items in progress. Set `ui.show_watch_status` to `false` in `config.yaml` to hide both markers in lists.

After a manual refresh (`r` or `R`), a check briefly appears beside each successfully refreshed library or column heading.

## Development

See the [architecture guide](docs/architecture.md) for the package layout, key workflows, and verification commands.

## License

MIT
