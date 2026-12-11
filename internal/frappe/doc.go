// Package frappe is weg's path to a local Frappe bench.
//
// Every call runs one embedded Python helper, weg_helper.py, with the
// bench's own interpreter, behind devbox when the bench has a devbox.json.
// The helper is installed as a file in weg's cache directory and started by
// path: devbox evaluates its arguments, so source passed with -c would be
// mangled. The request travels as JSON on the helper's stdin and the launch
// data in the environment, never as Python source built from strings.
//
// The helper replies with one JSON line on descriptor 3, a pipe weg passes
// in and names by its inode, so the helper's stdout and stderr stay free for
// the user's code and for Frappe. When a wrapper closed descriptor 3 or put
// something else there, the helper writes the reply to a 0600 file weg
// created for the call instead (docs/adr/0015). A call that leaves no reply
// on either channel fails and is never run again, because it may have
// written to the database.
//
// The bench comes from internal/project and the site from --site,
// WEG_SITE and the project's configuration; nothing here walks directories
// looking for one.
package frappe
