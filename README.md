# note

A terminal notes editor for plain-text notes in `~/Notes`. It shows a file list on the left and the editor on the right, and it saves as you type, like Notepad++.
It also highlights JSON, XML and YAML pasted into your notes, and formats any of them with one right-click.

![Right-click a block of JSON, XML or YAML to format it](docs/screenshots/format-menu.png)

## Features

- **Autosave.** Notes save 1.5 seconds after you stop typing. They also save when you switch notes, quit, or close the terminal window. Saves are atomic, so a crash never leaves a half-written file.
- **File list with folders.** Create, rename and delete notes and folders from the list, by keyboard or right-click. Deleted notes go to your Trash, not into oblivion.
- **Format JSON, XML and YAML.** Select some text, or just click inside a block, then right-click → **Format**, or press **Alt+F**. It works out which format it is, and Ctrl+Z undoes it.
- **Colour highlighting.** JSON, XML and YAML blocks inside ordinary `.txt` notes are coloured automatically, as are ```` ``` ```` fenced code blocks. Files such as `.json`, `.yaml`, `.go` and `.sql` are highlighted by type.
- **Search everything.** Ctrl+P searches every note's name and contents. Ctrl+F finds text in the current note.
- **Familiar keys.** Ctrl+C/X/V, Ctrl+Z/Y, Shift+arrows to select, mouse selection, double-click a word. There is an optional **vi mode** too.
- **Works over SSH.** Run it on a shared server and connect from macOS, Windows or Linux.
- **Safe with your files.** It keeps Windows line endings (CRLF) and byte-order marks as they are. Files that aren't UTF-8 open read-only, and binary files are refused.

![After formatting: the JSON and XML blocks are expanded and indented](docs/screenshots/formatted.png)

## Install

### Debian / Ubuntu

Download the `.deb` for your machine (`amd64` for most PCs and servers, `arm64` for ARM) from the [latest release](https://github.com/scott-hiemstra/note/releases/latest), then:

```sh
sudo apt install ./note_*_amd64.deb
```

### Fedora / RHEL / Rocky / Alma

```sh
sudo dnf install ./note-*.x86_64.rpm
```

### Any Linux (no package)

```sh
tar xzf note_*_linux_amd64.tar.gz
install -m 755 note ~/.local/bin/       # or: sudo install -m 755 note /usr/local/bin/
```

### From source

You need Go 1.27 or newer:

```sh
git clone https://github.com/scott-hiemstra/note.git
cd note
go build -o ~/.local/bin/note ./src
```

To **update**, install the newer package the same way. To **uninstall**, run `sudo apt remove note` or `sudo dnf remove note`. Your notes and settings are left alone.

### Optional: system clipboard

On a Linux desktop, copy and paste use `wl-clipboard` (Wayland) or `xclip` (X11) when they're installed:

```sh
sudo apt install wl-clipboard    # or xclip
```

Without them, copying still works through your terminal (see [Using it over SSH](#using-it-over-ssh)).

## Getting started

```sh
note                  # open ~/Notes (created on first run) and reopen your last note
note todo             # open ~/Notes/todo.txt, creating it if needed
note work/ideas.md    # sub-folders and other extensions work too
note --dir ~/team     # use a different notes folder for this session
note --version
```

- **New note:** press **Ctrl+N** and type a name. `.txt` is added unless you type an extension, and `projects/plan` creates the `projects` folder as well. Leave the name empty to get a timestamp name.
- **Open a note:** click it in the list, or move with the arrow keys and press Enter. **Ctrl+E** switches between the list and the editor.
- **Close a note:** **Ctrl+W**. It's saved first.
- **Rename, delete, new folder:** right-click in the list, or select an entry and press **r** (rename), **d** (move to Trash), **N** (new folder).
- **Everything else:** press **F1** for the full key list, or **F10** for a menu.

## Formatting JSON, XML and YAML

1. Put the cursor anywhere inside the block, or select exactly the text you want. A "block" is a run of lines between blank lines.
2. Right-click and pick **Format (auto-detect)**, or **Format as JSON / XML / YAML**. Alternatively press **Alt+F**.
3. Not what you wanted? Press **Ctrl+Z**.

Formatting details:

- JSON keeps its key order. **Minify JSON** does the reverse and puts it all on one line.
- XML keeps comments and namespaces.
- YAML keeps comments, and `[a, b]` / `{k: v}` inline lists and maps are expanded onto separate lines.
- If the block's first line is indented, the whole result keeps that indent.
- In `.json`, `.xml` and `.yaml` files, formatting with nothing selected formats the whole file.
- If the text doesn't parse, the status bar says why (for example `JSON: invalid character '}' (at byte 41)`) and nothing is changed.

The indent is 4 spaces by default (`format_indent` in the settings).

## Searching

![Ctrl+P searches every note](docs/screenshots/search.png)

- **Ctrl+P:** search all notes, by name and contents. Use ↑/↓ to choose and Enter to jump straight to the match.
- **Ctrl+F:** find in the current note. Enter or ↓ goes to the next match, ↑ to the previous, Esc closes. **F3** / **Shift+F3** repeat the search later.
- **Ctrl+G:** go to a line number.

Searches ignore case unless you type a capital letter.

## Keyboard shortcuts

| Keys | Action |
|---|---|
| Ctrl+N | New note |
| Ctrl+W | Close note |
| Ctrl+S | Save now (not needed: notes save themselves) |
| Ctrl+Q | Quit (everything is saved) |
| Ctrl+E | Switch between file list and editor (Ctrl+B also works outside tmux) |
| Ctrl+P / Ctrl+F / Ctrl+G | Search all notes / find in note / go to line |
| Ctrl+C / Ctrl+X / Ctrl+V | Copy / cut / paste |
| Ctrl+Z / Ctrl+Y | Undo / redo |
| Ctrl+A | Select all |
| Shift+arrows, Shift+Home/End | Select |
| Ctrl+← / Ctrl+→ | Previous / next word |
| Ctrl+D | Duplicate line(s) |
| Ctrl+K | Delete line(s) |
| Alt+↑ / Alt+↓ | Move line(s) up / down |
| Tab / Shift+Tab | Indent / unindent (works on several selected lines) |
| Alt+F | Format block or selection |
| Alt+Z / Alt+N / Alt+V | Toggle word wrap / line numbers / vi mode |
| F1 / F10 | Help / menu |
| F5 | Refresh the file list |

**In the file list:** Enter to open, ←/→ to fold or unfold folders, **n** new note, **N** new folder, **r** or **F2** rename, **d** or **Delete** move to Trash, **.** show hidden files, **Esc** back to the editor.

**Mouse:** click to place the cursor, drag to select, double-click to select a word, scroll with the wheel, and right-click for menus in both panes.

## Vi mode

Turn it on with **Alt+V**, from the F10 menu, or by starting with `note --vi`. The setting is remembered. The status bar shows the current mode (NORMAL, INSERT, VISUAL).

- **Moving:** `h j k l w b e W B E 0 ^ $ gg G f t F T ; , % { } H M L`, with counts such as `5j` or `3w`
- **Editing:** `i a I A o O x X s S r J ~ p P u Ctrl+R`, plus `C D Y`
- **Operators:** `d c y > < =` work with any motion (`dw`, `c$`, `y}`) and with text objects (`diw`, `ci"`, `da(`, `yi{`). Doubling an operator acts on whole lines (`dd`, `yy`, `3>>`).
- **Visual mode:** `v` and `V`, then `d y c > < = J ~ u U p o`
- **Search:** `/text`, `?text`, `n`, `N`, `*`, `#`
- **Commands:**
  - `:w`, `:q`, `:wq` save and quit; `:bd` closes the note; `:42` goes to line 42; `:noh` clears the search highlight
  - `:set wrap` / `nowrap` / `nu` / `nonu`
  - `:s/old/new/g`, `:%s/old/new/g` and `:'<,'>s/…` use Go regular expressions; `\1` refers to a group
  - `:fmt [json|xml|yaml]` formats
- **`=` formats** the selection, or `==` the block under the cursor.
- **Clipboard:** yanks and deletes go to the system clipboard, like vim's `clipboard=unnamedplus`.

Not supported: `.` (repeat last command), macros, named registers and marks.

## Using it over SSH

`note` works well on a shared server. Install the package there once; each person who connects gets their own `~/Notes` and settings. A shared team folder also works: `note --dir /srv/team-notes`. If two people change the same note, the second person is asked which version to keep.

Tips for the people connecting:

- **Terminal:** use a modern one, such as iTerm2, Ghostty, WezTerm or kitty on macOS, Windows Terminal on Windows, or any current Linux terminal. PuTTY works too.
- **Copying out of note** puts the text on *your own computer's* clipboard, using a terminal feature called OSC 52. iTerm2, Ghostty, WezTerm, kitty and Windows Terminal support it; macOS's built-in Terminal and PuTTY don't. If you use tmux on the server, add `set -g set-clipboard on` to `~/.tmux.conf`.
- **Pasting from your computer:** use your terminal's paste shortcut: Cmd+V on macOS, Ctrl+V or Ctrl+Shift+V in Windows Terminal, right-click in PuTTY.
- **On macOS**, the Alt shortcuts need the Option key to act as Alt. Turn on "Use Option as Meta key" in Terminal, "Esc+" for the Option key in iTerm2, or `macos-option-as-alt = true` in Ghostty. Otherwise use the right-click and F10 menus, which have the same actions.
- **tmux and screen:** `note` avoids tmux's Ctrl+B prefix; use Ctrl+E to switch panes. In GNU screen, Ctrl+A is the prefix, so press **Ctrl+A a** to select all, or use the right-click menu.
- **Selecting with the terminal instead of note** (for example to copy the screen) needs Shift-drag, or Option-drag on macOS. Plain mouse clicks go to note.

Terminals the server doesn't recognise (such as Ghostty's `xterm-ghostty` on older systems) and accounts without a UTF-8 locale are handled automatically.

## Settings

Settings live in `~/.config/note/config.yaml`, created on first run. Open it with **F10 → Open settings file**, edit it, and restart `note`.

| Setting | Default | What it does |
|---|---|---|
| `notes_dir` | `~/Notes` | Folder shown in the file list |
| `default_extension` | `.txt` | Added to new notes typed without an extension |
| `vi_mode` | `false` | Start in vi mode |
| `word_wrap` | `true` | Wrap long lines (Alt+Z) |
| `line_numbers` | `true` | Show line numbers (Alt+N) |
| `tab_width` | `4` | Width of a tab |
| `expand_tabs` | `true` | Tab key inserts spaces instead of a tab character |
| `format_indent` | `4` | Indent used when formatting JSON, XML and YAML |
| `autosave_delay_ms` | `1500` | How long after you stop typing before saving |
| `theme` | `monokai` | Colour scheme, any [Chroma style](https://xyproto.github.io/splash/docs/), e.g. `dracula`, `nord`, `github-dark`, or `github` for light terminals |
| `show_hidden` | `false` | Show dot-files in the list (`.` toggles it) |
| `sidebar_width` | `30` | Width of the file list |

Other files:

- `~/.cache/note/last-file`: the note to reopen at start-up
- `~/.local/share/Trash`: where deleted notes go. Your desktop's Trash shows them, and on a server you can restore them with `mv`.

## Troubleshooting

- **The terminal shows strange characters or no colours.** Use a terminal with 256-colour or true-colour support. If colours look washed out over SSH, run `export COLORTERM=truecolor` before starting `note`.
- **Alt+F does nothing on macOS.** See the Option key tip under [Using it over SSH](#using-it-over-ssh).
- **Ctrl+V pastes something old.** On Linux without `wl-clipboard` or `xclip`, Ctrl+V only knows what you copied inside `note`. Use the terminal's paste shortcut, or install one of those tools.
- **"File is not writable" / read-only.** The note's permissions don't allow writing, or the file isn't UTF-8. `note` won't change files it can't save safely.

## Development

The source is in `src/`. Build with `go build -o note ./src` and run the tests with `go test ./...`.

Every push and pull request is tested and packaged by GitHub Actions. The `.deb`, `.rpm` and `.tar.gz` files are attached to each run as **note-packages**. To publish a release, push a version tag:

```sh
git tag v0.2.0 && git push origin v0.2.0
```

## License

MIT. See [LICENSE](LICENSE).
