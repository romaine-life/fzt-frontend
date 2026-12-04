package frontend

// What the menu says when a sync, a save or a sign-in fails (FZTF-5, FZTA-30). The
// reader is the person at the screen, so the status line says what failed in words of
// what they were doing ("the menu didn't sync: can't reach the menu service"). What
// failed underneath (a Go error, an HTTP answer, OpenBao's account of a sign-in) is
// the cause, which goes whole to the log of the app hosting the menu through
// OnFailure, never to the screen.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	authclient "forgejo.romaine.life/romaine-life/auth-client"
)

// Failure is an error as the person at the screen reads it: Said, in this package's
// words, and Cause, what failed under it. Error is the whole of it, for a log.
type Failure struct {
	Said  string
	Cause error
}

func (f *Failure) Error() string {
	if f.Cause == nil {
		return f.Said
	}
	return f.Said + ": " + f.Cause.Error()
}

func (f *Failure) Unwrap() error { return f.Cause }

func fail(said string, cause error) error { return &Failure{Said: said, Cause: cause} }

// Said is what a screen shows for err: what each Failure along its chain says,
// outermost first, joined as a sentence runs into its reason. Anything else on the
// chain is for a log. With no Failure on it at all, it is otherwise.
func Said(err error, otherwise string) string {
	var parts []string
	for e := err; e != nil; e = errors.Unwrap(e) {
		if f, ok := e.(*Failure); ok && f.Said != "" && (len(parts) == 0 || parts[len(parts)-1] != f.Said) {
			parts = append(parts, f.Said)
		}
	}
	if len(parts) == 0 {
		return otherwise
	}
	return strings.Join(parts, ": ")
}

// OnFailure records a failure in full, cause and all, in the log of the app hosting
// the menu (fzt-automate's failure log); what is the action that failed. Nil records
// nothing.
var OnFailure func(what string, err error)

// Report records err through OnFailure and gives what the screen shows for it.
func Report(what string, err error) string {
	if OnFailure != nil {
		OnFailure(what, err)
	}
	return Said(err, what+" failed")
}

// answered is the failure when the menu service answers with an error, said as what
// the answer means for the person; the status goes to the log.
func answered(status int) error {
	var said string
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		said = "the menu service refused this PC's sign-in"
	case status == http.StatusConflict:
		said = "the menu changed elsewhere; sync first"
	case status >= 500:
		said = "the menu service is down or restarting; try again in a minute"
	default:
		said = "the menu service turned the request down"
	}
	return fail(said, fmt.Errorf("HTTP %d %s", status, http.StatusText(status)))
}

// signInFailed is the failure when this PC can't sign in with its machine key,
// said by what kind of failure it was; auth-client's account goes to the log.
func signInFailed(err error) error {
	said := "this PC couldn't sign in to the menu service"
	var auth *authclient.AuthError
	if errors.As(err, &auth) {
		switch auth.Kind {
		case "unreachable", "timeout":
			said += ": the sign-in service didn't answer"
		case "refused":
			said += ": the sign-in service turned this PC down"
		case "key":
			said += ": this PC's key is locked or missing"
		case "unregistered":
			said += ": this PC isn't enrolled"
		}
	}
	return fail(said, err)
}
