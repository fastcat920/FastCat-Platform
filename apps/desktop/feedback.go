package main

import "time"

// The same UI loop that displays a transient status owns its expiry.
// Copying never replaces the viewport, pending action, or a persistent error.
type memberFeedback struct {
	text  string
	until time.Time
}

func copyMessage(id string, copied bool) string {
	if !copied {
		return tr(fcFeedbackFailed)
	}
	switch id {
	case "copy:code":
		return tr(fcFeedbackCode)
	case "copy:link":
		return tr(fcFeedbackLink)
	case "copy:email":
		return tr(fcFeedbackEmail)
	case "copy:order":
		return tr(fcFeedbackOrder)
	default:
		return tr(fcFeedbackCopied)
	}
}

func (w *window) copyResult(id string, copied bool, now time.Time) {
	icon, duration := "✓  ", fcFeedbackToastMs
	if !copied {
		icon, duration = "!  ", fcFeedbackErrorMs
	}
	w.feedback = memberFeedback{text: icon + copyMessage(id, copied), until: now.Add(time.Duration(duration) * time.Millisecond)}
	w.paintFeedback()
}

func (w *window) clearFeedback() {
	if w.feedback.text != "" {
		w.feedback = memberFeedback{}
		w.paintFeedback()
	}
}

func (w *window) expireFeedback(now time.Time) {
	if w.feedback.text != "" && !now.Before(w.feedback.until) {
		w.clearFeedback()
	}
}

func (w *window) paintFeedback() {
	if host, ok := w.ui.(interface{ showFeedback(string) }); ok {
		host.showFeedback(w.feedback.text)
	}
}
