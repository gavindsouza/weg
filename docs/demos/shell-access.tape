# Read a document, call a whitelisted method and query the database of the
# project's site. make demos renders it against stand-ins for the tools.
Output shell-access.gif
Output shell-access.txt

Set Shell bash
Set Width 1100
Set Height 560
Set FontSize 16
Set Padding 16
Set TypingSpeed 35ms

Hide
Type `export PS1='> '; cd bench; printf '\033[H\033[2J\033[3J'`
Enter
Sleep 500ms
Show

Type "weg doc get ToDo TD-0001"
Sleep 300ms
Enter
Wait
Sleep 2s

Type "weg call frappe.client.get_count doctype=ToDo"
Sleep 300ms
Enter
Wait
Sleep 2s

Type "weg db query --json 'SELECT name, status, priority FROM tabToDo'"
Sleep 300ms
Enter
Wait
Sleep 4s
