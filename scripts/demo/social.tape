# The repository's social preview image (Settings → General → Social preview).
# Regenerate from the repository root with: vhs scripts/demo/social.tape

Output "/tmp/kiln-social.gif"

Set Shell "bash"
Set FontSize 34
Set Width 1280
Set Height 640
Set Padding 70
Set Theme "Catppuccin Mocha"
Set WindowBar Colorful

Hide
Type `export PS1='' && clear`
Enter
Type `clear && printf '\n\e[1;35mkiln\e[0m\n\n\e[1mChange a Go struct, get a safe SQL migration.\e[0m\n\n\e[2mTyped Go ORM · generated, linted migrations\nPostgreSQL · MySQL/MariaDB · SQLite · SQL Server\e[0m\n\n\e[36mgithub.com/mhdaslam790/kiln\e[0m\n'`
Enter
Sleep 300ms
Show
Sleep 500ms
Screenshot docs/assets/social-preview.png
