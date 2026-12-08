# The animated demo at the top of the README.
# Regenerate from the repository root with: vhs scripts/demo/demo.tape
# (needs vhs, https://github.com/charmbracelet/vhs, and Go)

Output docs/assets/demo.gif

Set Shell "bash"
Set FontSize 16
Set Width 1320
Set Height 660
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 35ms
Set WindowBar Colorful

Hide
Type "source scripts/demo/setup.sh && cd ${TMPDIR:-/tmp}/kiln-demo/todo && export PATH=${TMPDIR:-/tmp}/kiln-demo/bin:$PATH"
Enter
Type `export PS1='\[\e[1;35m\]todo\[\e[0m\] $ ' && alias vim='vim -u NONE -N -c "syntax on" -c "set number"' && clear`
Enter
Sleep 1s
Show

# 1. Add a field to a model
Type "cat internal/domain/todo.go"
Enter
Sleep 2s
Type "vim internal/domain/todo.go"
Enter
Sleep 1s
Type "8G"
Type "o"
Tab
Type 'Priority  int       `db:"priority"`'
Sleep 700ms
Escape
Type ":wq"
Sleep 300ms
Enter
Sleep 500ms
Type "clear"
Enter

# kiln writes the migration, and sees that existing rows need a default
Type "kiln diff add_priority"
Enter
Sleep 2s
Type "cat database/migrations/*_add_priority.go"
Enter
Sleep 4s
Type "kiln migrate up"
Enter
Sleep 3s
Type "clear"
Enter

# 2. Remove a field: kiln warns before it reaches production
Type "vim internal/domain/todo.go"
Enter
Sleep 1s
Type "7G"
Sleep 400ms
Type "dd"
Sleep 600ms
Type ":wq"
Sleep 300ms
Enter
Sleep 500ms
Type "kiln diff drop_title"
Enter
Sleep 11s
