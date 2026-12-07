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

Build: `go build -o ~/.local/bin/note .`   Tests: `go test ./...`
