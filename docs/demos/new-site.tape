# Make a new Frappe app with its own bench and site, and see it running.
# make demos renders it against stand-ins for the tools.
Output new-site.gif
Output new-site.txt

Set Shell bash
Set Width 1100
Set Height 620
Set FontSize 16
Set Padding 16
Set TypingSpeed 35ms

Hide
Type `export PS1='> '; printf '\033[H\033[2J\033[3J'`
Enter
Sleep 500ms
Show

Type "weg new tiny --frappe 15 --yes"
Sleep 300ms
Enter
Wait
Sleep 3s

Type "weg -C tiny status"
Sleep 300ms
Enter
Wait
Sleep 4s
