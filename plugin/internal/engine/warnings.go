package engine

// This file holds the report-once warnings and latches shared by the engine's
// reporters.

// latch remembers the one condition its holder last reported, so a persistent
// condition is not reported again on every attempt.
type latch struct {
	reported string
}

func (l *latch) first(key string) bool {
	if l.reported == key {
		return false
	}
	l.reported = key
	return true
}

func (l *latch) clear() {
	l.reported = ""
}

// rejectionWatch reports a refused activity once per distinct rejection.
type rejectionWatch struct {
	latch
}

func (w *rejectionWatch) observe(err error) bool {
	return w.first(err.Error())
}

func (w *rejectionWatch) accepted() {
	w.clear()
}
