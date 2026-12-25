# Friendly CLI

A terminal client for Friendly, built with [Bubble Tea](https://github.com/charmbracelet/bubbletea).

This is a fork of the [official CLI](https://git.getfriend.ly/cli). It runs on the forked
[Go SDK](https://git.getfriend.ly/ai/golang-sdk), pinned to its `main`.

## Installation

There's no official release for this project, so Go builds it from source. You need Go and Git:

```bash
GONOPROXY=git.getfriend.ly go install git.getfriend.ly/ai/cli/cmd/friendly@main
```

In PowerShell:

```powershell
$env:GONOPROXY = "git.getfriend.ly"
go install git.getfriend.ly/ai/cli/cmd/friendly@main
```

`GONOPROXY` skips Go's module proxy for this host, which can serve an old commit for `main`.

This puts `friendly` in `$GOBIN`, or in `$(go env GOPATH)/bin` when that isn't set. Make sure the folder is in your
`PATH`. Go 1.21 or later downloads the Go version the project needs by itself.

### Update

Run the same command again. `friendly --version` prints the version you have, which ends with the commit.

### Uninstall

Log out in the app first, which deletes your saved login, feed and drafts. Then delete the binary:

```bash
rm "$(go env GOPATH)/bin/friendly" # or "$(go env GOBIN)/friendly" when GOBIN is set
```

These stay until you delete them:

- `~/.config/friendly`, your config files
- `~/.local/state/friendly`, the debug log
- the `friendly` folder of your user cache folder (`~/Library/Caches` on macOS, `~/.cache` on Linux)

### Shameless plug

This project can be installed via [oku](https://github.com/y3owk1n/oku) with the following command:

```bash
oku add git+https://git.getfriend.ly/ai/cli

# then you can run it with
friendly
```

## Build

Requires Go 1.27.

```bash
git clone https://git.getfriend.ly/ai/cli
cd cli
make run
```

`make build` writes the binary to `bin/cli`.

## Nice supports

- `:` or `ctrl+k` searches every action, tab and friend. The footer shows only the most used keys, and `?` lists all of them.
- From 140 columns, a list and what it selects show side by side. A preview doesn't mark a post as read.
- `+` replies to a post with an emoji, the same ones as on the web.
- A post, reply or reaction shows right away, and the app sends it after 4 seconds. Until then `z` takes it back. `z`
  also takes back a skipped person. If a post fails to send, its text comes back as a draft.
- Images and avatars render in Ghostty and Kitty, also inside tmux with `allow-passthrough` on. Other terminals show images as colored blocks and avatars as initials.
- The composer has Vim keys, from [fude](https://github.com/y3owk1n/fude). It opens in insert mode, and `esc` in normal mode closes it. `:w` posts the draft, `:q` closes and keeps it, and `:q!` throws it away.
- New replies, mentions and friend requests show as desktop notifications while the terminal is in the background, and
  the window title counts what you haven't seen. `notifications = false` in [config.toml](docs/config.md) turns the
  notifications off.
- The app keeps one draft for a new post and one for each post you reply to, also after you quit.
- The feed of the last run shows while the new one loads. The app saves it and the drafts in the `friendly` folder of
  your user cache folder. Logging out deletes both, and the images you opened from posts.
- Pasting an image reads the clipboard with `osascript` on macOS, `powershell` on Windows, and `wl-paste` or `xclip` on
  Linux.
- Emoji shortcode supports
- LaTeX math, read the same way as on the web. Inline `$...$` becomes Unicode, so `$\alpha^2$` shows as α². Display
  math goes between `$$` lines or in a ` ```math ` block. It draws as an image with MathJax when the terminal has
  graphics, and as Unicode otherwise. Text the math font lacks, like CJK or emoji, draws with system fonts, which
  the app indexes once into `friendly/fonts` of the user cache folder. Math that neither can show stays as its source
- Drag, paste or attach (with auto path completion) for images. The composer shows the percentage sent. Ghostty,
  Kitty and Windows Terminal also show it in their progress bar
- Change any key in `~/.config/friendly/keys.toml`, see [docs/keys.md](docs/keys.md)
- Change the colors in `~/.config/friendly/theme.toml`, see [docs/theme.md](docs/theme.md)
- Turn images off or change how often the app checks for new posts in `~/.config/friendly/config.toml`, see
  [docs/config.md](docs/config.md)
- Start with another config folder through `FRIENDLY_CONFIG_DIR`
- [config/](config) holds every default config file, ready to copy to `~/.config/friendly`

## Floating friendly within tmux

Bind the following to your tmux config:

```txt
bind C-d display-popup -T "Friendly" -w 90% -h 80% -d "#{pane_current_path}" -E "friendly"
```

And you now have access to friendly anywhere within tmux.

## Development

```bash
make fmt   # gofmt
make lint  # golangci-lint
```

Set `FRIENDLY_DEBUG=1` or `2` to write a debug log, see [docs/debug.md](docs/debug.md).
