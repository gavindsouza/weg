// Package services runs a bench's processes under process-compose.
//
// process-compose is reached only over its unix socket: every argv it gets
// carries -U -u <socket>, and it never listens on a TCP port. devbox's own
// service commands are never used, because they force a TCP port and keep a
// registry outside the bench.
//
// The launcher starts in a session of its own, so it outlives weg and the
// terminal that ran it. Its process group and the group of every child are
// recorded in .weg/run/procs.json with the kernel start time of each group
// leader. Processes are never selected by name or by command line: weg acts
// only on the groups it recorded, after checking that the recorded start
// time still matches.
package services
