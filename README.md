# note

A terminal notes editor for `~/Notes`: a file list on the left and an editor on the right.
Notes save themselves (1.5 s after you stop typing, and on switch, quit or terminal close).
JSON, XML and YAML blocks are highlighted, and you can format them with a right-click or Alt+F.
Vi keys are optional (Alt+V).

    note                 # open ~/Notes (reopens the last note)
    note todo            # open or create ~/Notes/todo.txt
    note --vi / --novi   # turn vi mode on or off (remembered)

Press F1 inside for all keys, or F10 for the menu.
Settings: `~/.config/note/config.yaml`. The theme can be any Chroma style.

## Install

Download a package from the [Releases](https://github.com/scott-hiemstra/note/releases) page:

    sudo apt install ./note_*_amd64.deb      # Debian / Ubuntu
    sudo dnf install ./note-*.x86_64.rpm     # Fedora / RHEL

Or build it yourself (Go 1.27+):

    go build -o ~/.local/bin/note ./src

## Development

The source is in `src/`. Run the tests with `go test ./...`.
GitHub Actions tests and packages every push; the .deb and .rpm files are attached to each run.
To publish a release, push a version tag:

    git tag v0.1.0 && git push origin v0.1.0
