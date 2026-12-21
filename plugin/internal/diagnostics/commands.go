package diagnostics

// This file parses the plugin's status and check commands and builds their
// reports from one live reading.

// Command reports whether method is one of this plugin's commands and, when it
// is, runs it.
func (s *Service) Command(method string) (string, bool, error) {
	switch method {
	case "command.status":
		report, err := s.runStatus()
		return report, true, err
	case "command.check":
		report, err := s.runCheck()
		return report, true, err
	}
	return "", false, nil
}

// runStatus renders the status command's short table: the release, the current
// status, whether state is publishable, and the last publish outcome. The live
// reading wins over the stored one, which stands in only when the live reading
// has nothing to say.
func (s *Service) runStatus() (string, error) {
	view := s.read()
	ok, reason := view.publishable()
	rows := [][2]string{
		{"plugin", s.version},
		{"status", view.statusValue()},
		{"publishable", yesNo(ok, reason)},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", view.errorValue()},
	}
	return renderDiagnostics(rows), nil
}

// runCheck renders the check command: the same facts as status, each marked ok
// or failed, plus a final verdict. A check that finds a problem still returns
// the report rather than an error, because the report is the useful output and
// an error would replace it with one line.
func (s *Service) runCheck() (string, error) {
	view := s.read()
	ok, reason := view.publishable()
	statusOK := view.stateErr == nil && view.haveState && view.state.Status != ""
	errorOK := view.recordErr == nil && view.record.LastError == ""
	allOK := statusOK && ok && errorOK
	result := "attention"
	if allOK {
		result = "ok"
	}

	rows := [][2]string{
		{"status", verdict(statusOK, view.statusValue())},
		{"snapshot", verdict(ok, verdictReason(ok, reason, "publishable"))},
		{"last publish", timeValue(view.record.LastPublishMS)},
		{"last error", verdict(errorOK, view.errorValue())},
		{"result", verdict(allOK, result)},
	}
	return renderDiagnostics(rows), nil
}
