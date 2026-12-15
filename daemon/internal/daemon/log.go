package daemon

// This file is the daemon's optional log file. A terminal and a service manager
// that captures stderr both have a place for the daemon's lines; a Windows logon
// task does not, so --log-file gives the task an answer that is not a redirect
// through cmd. The file is appended rather than truncated, because each start is
// one more run in a history the user may need to read backwards.

import "os"

// OpenLog opens path for appending the daemon's log lines.
//
// The file is created with owner-only permissions, matching the configuration
// and state the daemon already reads. The parent directory is deliberately not
// created: a path that does not exist is a typo in a flag or in the task the
// installer wrote, and creating a tree around it would hide the mistake.
func OpenLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
