# Move a bench from Frappe 15 to 16: weg sync shows the plan and stops
# until the change is allowed, then runs it with a backup first. make demos
# renders it against stand-ins for the tools.
Output version-change.gif
Output version-change.txt

Set Shell bash
Set Width 1200
Set Height 720
Set FontSize 15
Set Padding 16
Set TypingSpeed 35ms

Hide
Type `export PS1='> ' GIT_PAGER=cat; cd bench; s=$(<weg.toml); printf '%s\n' "${s/version = \"15\"/version = \"16\"}" >weg.toml; printf '\033[H\033[2J\033[3J'`
Enter
Sleep 500ms
Show

Type "git diff weg.toml"
Sleep 300ms
Enter
Wait
Sleep 2s

Type "weg sync"
Sleep 300ms
Enter
Wait
Sleep 4s

Type "weg sync --allow-version-change"
Sleep 300ms
Enter
Wait
Sleep 5s
