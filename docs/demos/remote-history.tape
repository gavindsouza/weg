# Clone a remote site into git, read its history, change a Server Script
# and push it back. make demos renders it against a fake site.
Output remote-history.gif
Output remote-history.txt

Set Shell bash
Set Width 1100
Set Height 660
Set FontSize 16
Set Padding 16
Set TypingSpeed 35ms

Hide
Type `export PS1='> ' GIT_PAGER=cat WEG_API_KEY=demo WEG_API_SECRET=demo; printf '\033[H\033[2J\033[3J'`
Enter
Sleep 500ms
Show

Type "weg remote clone $SITE catalog"
Sleep 300ms
Enter
Wait /Y.n\]:/
Sleep 1s
Type "n"
Enter
Wait
Sleep 3s

Type "git -C catalog log --stat --format='%h %an: %s'"
Sleep 300ms
Enter
Wait
Sleep 5s

Hide
Type `cd catalog; s=$(<custom/server_script/greet.py); printf '%s' "${s/hello/hello, world}" >custom/server_script/greet.py; printf '\033[H\033[2J\033[3J'`
Enter
Sleep 500ms
Show

Type "git diff"
Sleep 300ms
Enter
Wait
Sleep 2s

Type "git commit -qam 'greet: say hello, world'"
Sleep 300ms
Enter
Wait

Type "weg remote push --dry-run"
Sleep 300ms
Enter
Wait
Sleep 2s

Type "weg remote push"
Sleep 300ms
Enter
Wait
Sleep 4s
